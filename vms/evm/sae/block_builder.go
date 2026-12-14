// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/txpool"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/params"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/hook"
	"github.com/ava-labs/avalanchego/vms/evm/saexec"
	"github.com/ava-labs/avalanchego/vms/evm/txgossip"
	"github.com/ava-labs/avalanchego/vms/evm/worstcase"

	saeparams "github.com/ava-labs/avalanchego/vms/evm/params"
	saetypes "github.com/ava-labs/avalanchego/vms/evm/types"
)

// blockBuilder hides [blockBuilderG]'s generic type behind non-generic methods.
type blockBuilder interface {
	// new constructs a [blocks.Block] with the provided arguments. It is
	// allowed for parent and lastSettled to be nil as an indication that the
	// block hasn't yet been verified.
	new(eth *types.Block, parent, lastSettled *blocks.Block) (*blocks.Block, error)
	// build a new block on top of the provided parent. The block context MAY be
	// nil.
	build(ctx context.Context, bCtx *block.Context, parent *blocks.Block) (*blocks.Block, error)
	// rebuild attempts to build a block identical to the provided block. If the
	// provided block contains any invalid components, those components will be
	// set to their valid counterparts in the returned block. The block context
	// MAY be nil.
	rebuild(ctx context.Context, bCtx *block.Context, parent, block *blocks.Block) (*blocks.Block, error)
	// prepare passes the header of the block that would be built on parent
	// now to [ExternalBuilder.Prepare], if there is an external builder. It
	// returns an error if no block can be built on parent now.
	prepare(parent *blocks.Block) error
}

type blockBuilderG[T hook.Transaction] struct {
	hooks   hook.PointsG[T]
	now     func() time.Time
	log     logging.Logger
	exec    *saexec.Executor
	mempool *txgossip.Set
	source  saetypes.BlockSource

	// external MAY be nil, in which case blocks are built from the mempool.
	external        ExternalBuilder
	externalTimeout time.Duration
}

func (b *blockBuilderG[_]) new(eth *types.Block, parent, lastSettled *blocks.Block) (*blocks.Block, error) {
	return blocks.New(eth, parent, lastSettled, b.hooks, b.log)
}

func (b *blockBuilderG[_]) build(
	ctx context.Context,
	bCtx *block.Context,
	parent *blocks.Block,
) (*blocks.Block, error) {
	return b.buildWithTxs(
		ctx,
		bCtx,
		parent,
		b.mempool.TransactionsByPriority,
		b.external,
		b.hooks,
		saeparams.TargetBlockBytes,
	)
}

func (b *blockBuilderG[_]) rebuild(
	ctx context.Context,
	bCtx *block.Context,
	parent *blocks.Block,
	block *blocks.Block,
) (*blocks.Block, error) {
	// Moving sender caching into [VM.ParseBlock] is not robust as there is
	// insufficient spam protection, so it must be done here.
	signer := block.Signer(b.exec.ChainConfig())
	core.SenderCacher.Recover(signer, block.Transactions()) // asynchronous

	txs := make([]*txgossip.LazyTransaction, len(block.Transactions()))
	for i, tx := range block.Transactions() {
		s, err := types.Sender(signer, tx)
		if err != nil {
			return nil, fmt.Errorf("recovering sender of tx %#x: %v", tx.Hash(), err)
		}

		feeCap, err := uint256FromBig(tx.GasFeeCap())
		if err != nil {
			return nil, fmt.Errorf("tx %#x fee cap: %v", tx.Hash(), err)
		}
		tipCap, err := uint256FromBig(tx.GasTipCap())
		if err != nil {
			return nil, fmt.Errorf("tx %#x tip cap: %v", tx.Hash(), err)
		}

		txs[i] = &txgossip.LazyTransaction{
			LazyTransaction: &txpool.LazyTransaction{
				Hash:      tx.Hash(),
				Tx:        tx,
				GasFeeCap: feeCap,
				GasTipCap: tipCap,
				Gas:       tx.Gas(),
			},
			Sender: s,
		}
	}

	rebuilder, err := b.hooks.BlockRebuilderFrom(block.EthBlock())
	if err != nil {
		return nil, fmt.Errorf("%T.BlockRebuilderFrom(%#x): %v", b.hooks, block.Hash(), err)
	}
	return b.buildWithTxs(
		ctx,
		bCtx,
		parent,
		func(txpool.PendingFilter) iter.Seq[*txgossip.LazyTransaction] { return slices.Values(txs) },
		nil, // the block's own txs, not a new proposal
		rebuilder,
		saeparams.MaxBlockBytes,
	)
}

func (b *blockBuilderG[_]) prepare(parent *blocks.Block) error {
	if b.external == nil {
		return nil
	}
	start, err := b.startBlock(parent, b.hooks)
	if err != nil {
		b.log.Debug("Not preparing external builder yet",
			zap.Uint64("parent_height", parent.Height()),
			zap.Stringer("parent_hash", parent.Hash()),
			zap.Error(err),
		)
		return err
	}
	b.external.Prepare(start.hdr)
	return nil
}

var (
	errBlockTimeUnderMinimum = errors.New("block time under minimum allowed time")
	errBlockTimeBeforeParent = errors.New("block time before parent time")
	errBlockTimeAfterMaximum = errors.New("block time after maximum allowed time")
	errExecutionLagging      = errors.New("execution lagging for settlement")
	errZeroSettledMarker     = errors.New("all-zero settlement marker indistinguishable from a synchronous block")
)

// startedBlock is a new block before any transactions are included.
type startedBlock struct {
	// hdr has its worst-case fields set.
	hdr         *types.Header
	lastSettled *blocks.Block
	// state is the worst-case state at the start of the block.
	state *worstcase.State
	// log describes the block.
	log logging.Logger
}

// startBlock starts a new block on parent.
func (b *blockBuilderG[T]) startBlock(
	parent *blocks.Block,
	builder hook.BlockBuilder[T],
) (*startedBlock, error) {
	hdr, err := builder.BuildHeader(parent.Header())
	if err != nil {
		return nil, err
	}

	log := b.log.With(
		zap.Uint64("parent_height", parent.Height()),
		zap.Stringer("parent_hash", parent.Hash()),
		zap.Uint64("block_time", hdr.Time),
	)
	if hdr.Root != (common.Hash{}) || hdr.GasLimit != 0 || hdr.BaseFee != nil || hdr.GasUsed != 0 {
		log.Warn("Block builder returned header with at least one reserved field set",
			zap.Stringer("root", hdr.Root),
			zap.Uint64("gas_limit", hdr.GasLimit),
			zap.Stringer("base_fee", hdr.BaseFee),
			zap.Uint64("gas_used", hdr.GasUsed),
		)
	}

	lastSettled, err := lastToSettle(b.hooks, hdr, parent, b.now(), log)
	if err != nil {
		return nil, err
	}

	log = log.With(
		zap.Uint64("last_settled_height", lastSettled.Height()),
		zap.Stringer("last_settled_hash", lastSettled.Hash()),
		zap.Stringer("last_settled_gas_time", lastSettled.ExecutedByGasTime()),
	)

	state, err := worstcase.NewState(b.hooks, b.exec.ChainConfig(), lastSettled, b.exec)
	if err != nil {
		log.Warn("Worst-case state not able to be created",
			zap.Error(err),
		)
		return nil, err
	}

	unsettled := blocks.Range(lastSettled, parent)
	for _, block := range unsettled {
		blockLog := log.With(
			zap.Uint64("block_height", block.Height()),
			zap.Stringer("block_hash", block.Hash()),
		)
		if err := state.StartBlock(block.Header()); err != nil {
			blockLog.Warn("Could not start historical worst-case calculation",
				zap.Error(err),
			)
			return nil, fmt.Errorf("starting worst-case state for block %d: %v", block.Height(), err)
		}
		for i, tx := range block.Transactions() {
			if err := state.ApplyTx(tx); err != nil {
				blockLog.Warn("Could not apply tx during historical worst-case calculation",
					zap.Int("tx_index", i),
					zap.Stringer("tx_hash", tx.Hash()),
					zap.Error(err),
				)
				return nil, fmt.Errorf("applying tx %#x in block %d to worst-case state: %v", tx.Hash(), block.Height(), err)
			}
		}
		ops, err := b.hooks.EndOfBlockOps(block.EthBlock())
		if err != nil {
			blockLog.Warn("Could not extract ops during historical worst-case calculation",
				zap.Error(err),
			)
			return nil, fmt.Errorf("extracting ops of block %d to worst-case state: %v", block.Height(), err)
		}
		for i, op := range ops {
			if err := state.Apply(op); err != nil {
				blockLog.Warn("Could not apply op during historical worst-case calculation",
					zap.Int("op_index", i),
					zap.Stringer("op_id", op.ID),
					zap.Error(err),
				)
				return nil, fmt.Errorf("applying op at end of block %d to worst-case state: %v", block.Height(), err)
			}
		}
		if _, err := state.FinishBlock(); err != nil {
			blockLog.Warn("Could not finish historical worst-case calculation",
				zap.Error(err),
			)
			return nil, fmt.Errorf("finishing worst-case state for block %d: %v", block.Height(), err)
		}
	}

	hdr.Root = lastSettled.PostExecutionStateRoot()
	if err := state.StartBlock(hdr); err != nil {
		// A full queue is a normal mode of operation (backpressure working as
		// intended) so should not be a warning.
		logTo := log.Warn
		if errors.Is(err, worstcase.ErrQueueFull) {
			logTo = log.Debug
		}
		logTo("Could not start worst-case block calculation",
			zap.Error(err),
		)
		return nil, fmt.Errorf("starting worst-case state for new block: %w", err)
	}

	hdr.GasLimit = state.GasLimit()
	hdr.BaseFee = state.BaseFee().ToBig()
	return &startedBlock{
		hdr:         hdr,
		lastSettled: lastSettled,
		state:       state,
		log:         log,
	}, nil
}

// buildWithTxs implements the block-building logic shared by [blockBuilder.build]
// and [blockBuilder.rebuild]. The block context MAY be nil.
//
// blockByteBudget caps the cumulative serialized size of included
// transactions and end-of-block ops.
//
// If external is non-nil, the block starts with the transactions it proposes,
// if they can all be included (see [blockBuilderG.proposedTxs]).
func (b *blockBuilderG[T]) buildWithTxs(
	ctx context.Context,
	bCtx *block.Context,
	parent *blocks.Block,
	pendingTxs func(txpool.PendingFilter) iter.Seq[*txgossip.LazyTransaction],
	external ExternalBuilder,
	builder hook.BlockBuilder[T],
	blockByteBudget uint64,
) (*blocks.Block, error) {
	start, err := b.startBlock(parent, builder)
	if err != nil {
		return nil, err
	}
	hdr, lastSettled, state, log := start.hdr, start.lastSettled, start.state, start.log

	// Proposed transactions, if any, lead the block.
	included, includedBytes := b.proposedTxs(ctx, external, hdr, state, blockByteBudget, log)
	for ltx := range pendingTxs(txpool.PendingFilter{
		BaseFee: state.BaseFee(),
	}) {
		// If we don't have enough gas remaining in the block for the minimum
		// gas amount, we are done including transactions.
		if remainingGas := state.GasLimit() - state.GasUsed(); remainingGas < params.TxGas {
			break
		}
		txLog := log.With(
			zap.Stringer("tx_hash", ltx.Hash),
			zap.Int("tx_index", len(included)),
			zap.Stringer("sender", ltx.Sender),
		)

		tx, ok := ltx.Resolve()
		if !ok {
			txLog.Debug("Could not resolve lazy transaction")
			continue
		}

		// Skip transactions that would push the block past its serialized-byte
		// budget, even if mempool admission accepted more bytes than the
		// gas-per-byte rule intends. The budget is shared with the
		// end-of-block ops appended below.
		txBytes := tx.Size()
		if includedBytes+txBytes > blockByteBudget {
			txLog.Debug("Skipping transaction: block byte budget reached",
				zap.Uint64("tx_bytes", txBytes),
				zap.Uint64("included_bytes", includedBytes),
			)
			continue
		}

		// The [saexec.Executor] checks the worst-case balance before tx
		// execution so we MUST record it at the equivalent point, before
		// ApplyTx().
		if err := state.ApplyTx(tx); err != nil {
			txLog.Debug("Could not apply transaction", zap.Error(err))
			continue
		}
		txLog.Trace("Including transaction")
		included = append(included, tx)
		includedBytes += txBytes
	}
	var includedOps []T
	for tx := range builder.PotentialEndOfBlockOps(ctx, hdr, lastSettled.Hash(), b.source) {
		// TODO(StephenButtolph): Return additional information from
		// [hook.PointsG.PotentialEndOfBlockOps] to terminate the loop early
		// when there is insufficient block space remaining.

		op := tx.AsOp()
		opLog := log.With(
			zap.Stringer("op_id", op.ID),
			zap.Int("op_index", len(includedOps)),
		)

		// Ops are carried in the built block, so they consume the same byte
		// budget as the transactions included above.
		opBytes := tx.Size()
		if includedBytes+opBytes > blockByteBudget {
			opLog.Debug("Skipping op: block byte budget reached",
				zap.Uint64("op_bytes", opBytes),
				zap.Uint64("included_bytes", includedBytes),
			)
			continue
		}

		if err := state.Apply(op); err != nil {
			opLog.Debug("Could not apply op", zap.Error(err))
			continue
		}
		opLog.Trace("Including op")
		includedOps = append(includedOps, tx)
		includedBytes += opBytes
	}
	hdr.GasUsed = state.GasUsed()

	bounds, err := state.FinishBlock()
	if err != nil {
		log.Warn("Could not finish worst-case block calculation",
			zap.Error(err),
		)
		return nil, fmt.Errorf("finishing worst-case state for new block: %v", err)
	}

	var receipts types.Receipts
	settling := blocks.Range(parent.LastSettled(), lastSettled)
	for _, b := range settling {
		receipts = append(receipts, b.Receipts()...)
	}

	// All fields of [hook.Settled] MUST be populated, otherwise state sync
	// and recovery will not function correctly.
	settledGasTime := lastSettled.ExecutedByGasTime()
	settled := hook.Settled{
		Height:       lastSettled.NumberU64(),
		GasUnix:      settledGasTime.Unix(),
		GasNumerator: settledGasTime.Fraction().Numerator,
		Excess:       settledGasTime.Excess(),
	}
	if settled == (hook.Settled{}) {
		// An all-zero marker implies pre-SAE (see [hook.Synchronous]),
		// executing the block with the worst-case fee in its header.
		log.Error("Settlement marker would indicate synchronous execution")
		return nil, errZeroSettledMarker
	}

	ethB, err := builder.BuildBlock(hdr, bCtx, included, receipts, includedOps, settled)
	if err != nil {
		return nil, err
	}

	block, err := b.new(ethB, parent, lastSettled)
	if err != nil {
		return nil, err
	}
	block.SetWorstCaseBounds(bounds)
	return block, nil
}

// maxFutureBlockDuration is the maximum time from the current time allowed for
// blocks before they're considered future blocks and fail parsing or
// verification.
const (
	maxFutureBlockSeconds  uint64 = 10
	maxFutureBlockDuration        = time.Duration(maxFutureBlockSeconds) * time.Second
)

func lastToSettle(
	hooks hook.Points,
	hdr *types.Header,
	parent *blocks.Block,
	now time.Time,
	log logging.Logger,
) (*blocks.Block, error) {
	bTime := hooks.BlockTime(hdr)
	pTime := hooks.BlockTime(parent.Header())

	// It is allowed for [hook.BlockBuilder] to further constrain the allowed
	// block times. However, every block MUST at least satisfy these basic
	// sanity checks.
	if bTime.Unix() < saeparams.TauSeconds {
		return nil, fmt.Errorf("%w: %d < %d", errBlockTimeUnderMinimum, hdr.Time, saeparams.TauSeconds)
	}
	if bTime.Compare(pTime) < 0 {
		return nil, fmt.Errorf("%w: %s < %s", errBlockTimeBeforeParent, bTime.String(), pTime.String())
	}
	maxTime := now.Add(maxFutureBlockDuration)
	if bTime.Compare(maxTime) > 0 {
		return nil, fmt.Errorf("%w: %s > %s", errBlockTimeAfterMaximum, bTime.String(), maxTime.String())
	}

	// Underflow of Add(-tau) is prevented by the above check.
	lastSettled, ok, err := blocks.LastToSettleAt(bTime.Add(-saeparams.Tau), parent)
	if err != nil {
		return nil, err
	}
	if !ok {
		log.Debug("Execution lagging when determining last block to settle")
		return nil, errExecutionLagging
	}
	return lastSettled, nil
}
