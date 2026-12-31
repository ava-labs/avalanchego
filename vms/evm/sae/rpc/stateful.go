// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package rpc

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/common/math"
	"github.com/ava-labs/libevm/consensus"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/eth/tracers"
	"github.com/ava-labs/libevm/libevm/ethapi"
	"github.com/ava-labs/libevm/params"
	"github.com/ava-labs/libevm/rlp"
	"github.com/ava-labs/libevm/rpc"
	"github.com/ava-labs/libevm/trie"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/hook"
	"github.com/ava-labs/avalanchego/vms/evm/saexec"
	"github.com/ava-labs/avalanchego/vms/evm/worstcase"
)

var noopRelease tracers.StateReleaseFunc = func() {}

func (b *backend) RPCEVMTimeout() time.Duration {
	return b.config.CallTimeout
}

func (b *backend) RPCGasCap() uint64 {
	return b.config.GasCap
}

func (*backend) Engine() consensus.Engine {
	return (*coinbaseAsAuthor)(nil)
}

type coinbaseAsAuthor struct {
	consensus.Engine
}

func (*coinbaseAsAuthor) Author(h *types.Header) (common.Address, error) {
	return h.Coinbase, nil
}

func (b *backend) GetEVM(ctx context.Context, msg *core.Message, sdb *state.StateDB, hdr *types.Header, cfg *vm.Config, bCtx *vm.BlockContext) *vm.EVM {
	if bCtx == nil {
		bCtx = new(vm.BlockContext)
		*bCtx = core.NewEVMBlockContext(hdr, b.ChainContext(), &hdr.Coinbase)
	}
	txCtx := core.NewEVMTxContext(msg)
	return vm.NewEVM(*bCtx, txCtx, sdb, b.ChainConfig(), *cfg)
}

// StateAndHeaderByNumber performs the same faking as
// [backend.StateAndHeaderByNumberOrHash].
func (b *backend) StateAndHeaderByNumber(ctx context.Context, num rpc.BlockNumber) (*state.StateDB, *types.Header, error) {
	return b.StateAndHeaderByNumberOrHash(ctx, rpc.BlockNumberOrHashWithNumber(num))
}

// StateAndHeaderByNumberOrHash fakes the returned [types.Header] to contain
// post-execution results, mimicking a synchronous block. The [state.StateDB] is
// opened at the post-execution root, as carried by the faked header.
func (b *backend) StateAndHeaderByNumberOrHash(ctx context.Context, numOrHash rpc.BlockNumberOrHash) (*state.StateDB, *types.Header, error) {
	if !b.config.ResolvePendingToLastExecuted {
		if n, ok := numOrHash.Number(); ok && n == rpc.PendingBlockNumber {
			return nil, nil, errors.New("state not available for pending block")
		}
	}

	numOrHash.RequireCanonical = true
	n, _, err := blocks.ResolveRPCNumberOrHash(b, numOrHash)
	if err != nil {
		return nil, nil, err
	}

	sdb, bl, err := b.stateAtBlock(ctx, n)
	if err != nil {
		return nil, nil, err
	}

	return sdb, executedHeader(bl), nil
}

// StateAtBlock returns the state database after executing the given block.
//
// The following flags are ignored:
// - reexec     // TODO(alarso16): Configure the tracer API to have a different maximum depth.
// - base       // TODO(alarso16): Re-use previous state in `debug_traceChain` if possible.
// - readOnly   // Ignored because all APIs are read only.
// - preferDisk // Ignored base isn't used either.
//
// Like geth, SAE requires that the underlying trie data must still be present
// in the state cache/DB for [state.New] to succeed. This means tracing is
// limited to recent blocks whose trie data has not been pruned (or requires an
// archival node for older blocks).
//
// Reference: https://geth.ethereum.org/docs/developers/evm-tracing#state-availability
//
//nolint:revive // General-purpose types lose the meaning of args if unused ones are removed
func (b *backend) StateAtBlock(ctx context.Context, block *types.Block, reexec uint64, base *state.StateDB, readOnly bool, preferDisk bool) (*state.StateDB, tracers.StateReleaseFunc, error) {
	sdb, _, err := b.stateAtBlock(ctx, block.NumberU64())
	if err != nil {
		return nil, nil, err
	}
	return sdb, noopRelease, nil
}

// stateAtBlock returns the state after executing block num, along with the
// stored block it was restored from.
func (b *backend) stateAtBlock(ctx context.Context, num uint64) (*state.StateDB, *blocks.Block, error) {
	sdb, lastBlock, toReexec, err := b.lastBlockWithState(ctx, num)
	if err != nil {
		return nil, nil, err
	}

	// TODO(#5999): Remove this reconstruction throttler.
	if len(toReexec) > 0 && b.replaySlots != nil {
		select {
		case b.replaySlots <- struct{}{}:
			defer func() { <-b.replaySlots }()
		case <-ctx.Done():
			return nil, nil, context.Cause(ctx)
		}
	}

	var (
		hooks    = b.Hooks()
		config   = b.ChainConfig()
		chainCtx = b.ChainContext()
		log      = b.Logger()
	)
	for _, nextBlock := range toReexec {
		if ctx.Err() != nil {
			return nil, nil, context.Cause(ctx)
		}

		// A settled block has no ancestry, which [saexec.Execute] requires,
		// so it is rebuilt on top of the previous block.
		toExecute, err := b.NewBlock(nextBlock.EthBlock(), lastBlock, nil)
		if err != nil {
			return nil, nil, fmt.Errorf("constructing SAE block %d: %w", nextBlock.NumberU64(), err)
		}
		_, err = saexec.Execute(toExecute, sdb, hooks, config, chainCtx, log)
		if err != nil {
			return nil, nil, fmt.Errorf("re-executing block %d: %w", nextBlock.NumberU64(), err)
		}

		// A normal execution would commit this state or store it in the triedb.
		sdb.Finalise(config.IsEIP158(toExecute.Number()))

		lastBlock = nextBlock // The stored block is marked as executed.
	}

	// TODO(alarso16): Hashing is an expensive operation and is only used here
	// to check if there was an error during re-execution. Add metrics to
	// determine whether this check is prohibitively expensive.
	got := sdb.IntermediateRoot(config.IsEIP158(lastBlock.Number()))
	want := lastBlock.PostExecutionStateRoot()
	if got != want {
		return nil, nil, fmt.Errorf(
			"incorrect state root on reconstruction: block %d produced %s, want %s",
			lastBlock.NumberU64(),
			got,
			want,
		)
	}

	return sdb, lastBlock, nil
}

// lastBlockWithState searches backwards from block num for the most recent
// block with available post-execution state. It returns that state and block,
// along with the blocks (in ascending order, excluding the found block) that
// must be re-executed on top of it to reach the state of block num.
func (b *backend) lastBlockWithState(ctx context.Context, num uint64) (*state.StateDB, *blocks.Block, []*blocks.Block, error) {
	// TODO(alarso16): determine using commit interval and settlement height, or with user option
	const maxReexec = 8192

	var (
		toReexec    []*blocks.Block
		errNotFound = new(trie.MissingNodeError)
	)
	for i := range min(num, maxReexec) + 1 {
		if ctx.Err() != nil {
			return nil, nil, nil, context.Cause(ctx)
		}
		rpcNum := rpc.BlockNumber(num - i) // #nosec G115 -- won't overflow for a while.
		bl, err := b.restoreExecutedBlock(ctx, rpc.BlockNumberOrHashWithNumber(rpcNum))
		if err != nil {
			return nil, nil, nil, err
		}
		sdb, err := b.StateDB(bl.PostExecutionStateRoot())
		switch {
		case errors.As(err, &errNotFound):
			toReexec = append(toReexec, bl)
			continue
		case err != nil:
			return nil, nil, nil, fmt.Errorf("looking for state root %s at height %d: %w", bl.PostExecutionStateRoot(), bl.NumberU64(), err)
		}
		slices.Reverse(toReexec)
		return sdb, bl, toReexec, nil
	}

	return nil, nil, nil, fmt.Errorf("no state found for block %d or any of its %d ancestors", num, maxReexec)
}

// StateAtTransaction returns the execution environment of a particular
// transaction within a block. It replays all preceding transactions to produce
// the state just before the target transaction, then returns the message and
// block context needed for tracing. Replay does not apply end-of-block
// operations, record block progress, or publish receipts.
//
// reexec is ignored. TODO(alarso16): Configure the tracer API to have a different maximum depth.
//
//nolint:revive // General-purpose types lose the meaning of args if unused ones are removed
func (b *backend) StateAtTransaction(ctx context.Context, ethB *types.Block, txIndex int, reexec uint64) (*core.Message, vm.BlockContext, *state.StateDB, tracers.StateReleaseFunc, error) {
	var bCtx vm.BlockContext
	if ethB.NumberU64() == 0 {
		return nil, bCtx, nil, nil, errors.New("no transactions in genesis")
	}
	txs := ethB.Transactions()
	if txIndex < 0 || txIndex >= len(txs) {
		return nil, bCtx, nil, nil, fmt.Errorf("transaction index %d out of range [0, %d)", txIndex, len(txs))
	}

	stateDB, parent, err := b.stateAtBlock(ctx, ethB.NumberU64()-1)
	if err != nil {
		return nil, bCtx, nil, nil, err
	}
	block, err := b.NewBlock(ethB, parent, nil)
	if err != nil {
		return nil, bCtx, nil, nil, fmt.Errorf("constructing SAE block: %v", err)
	}

	// Replay transactions 0..txIndex-1 to produce the state just before the
	// target transaction.
	result, err := saexec.Execute(
		block,
		stateDB,
		b.Hooks(),
		b.ChainConfig(),
		b.ChainContext(),
		b.Logger(),
		saexec.WithMaxNumTxs(uint(txIndex)),
		saexec.SkipEndOfBlockOps(),
	)
	if err != nil {
		return nil, bCtx, nil, nil, err
	}

	msg, err := core.TransactionToMessage(txs[txIndex], result.Signer, result.BaseFee.ToBig())
	if err != nil {
		return nil, bCtx, nil, nil, err
	}
	return msg, result.BlockCtx, stateDB, noopRelease, nil
}

// EstimateGas returns at least the gas limit that the mempool requires for a
// transaction of this size, which can exceed the gas used by execution.
func (b *blockChainAPI) EstimateGas(ctx context.Context, args ethapi.TransactionArgs, blockNrOrHash *rpc.BlockNumberOrHash, overrides *ethapi.StateOverride) (hexutil.Uint64, error) {
	used, err := b.BlockChainAPI.EstimateGas(ctx, args, blockNrOrHash, overrides)
	if err != nil {
		return 0, err
	}
	minForBytes, err := b.b.minGasForArgs(args)
	if err != nil {
		return 0, err
	}
	return max(used, minForBytes), nil
}

// CreateAccessList returns a gasUsed of at least the gas limit that the mempool
// requires for a transaction of this size, including the returned access list.
func (b *blockChainAPI) CreateAccessList(ctx context.Context, args ethapi.TransactionArgs, blockNrOrHash *rpc.BlockNumberOrHash) (*ethapi.AccessListResult, error) {
	res, err := b.BlockChainAPI.CreateAccessList(ctx, args, blockNrOrHash)
	if err != nil {
		return nil, err
	}
	// Clients may also use gasUsed as a gas limit, and will send the
	// transaction with the returned access list rather than their own.
	args.AccessList = res.Accesslist
	minForBytes, err := b.b.minGasForArgs(args)
	if err != nil {
		return nil, err
	}
	res.GasUsed = max(res.GasUsed, minForBytes)
	return res, nil
}

// GetProof overrides [ethapi.BlockChainAPI.GetProof] to apply any
// [hook.StateKeyTransformer] registered on the chain's hooks before generating
// storage proofs, so that proven trie paths match the keys read via
// [state.StateDB.GetState].
func (b *blockChainAPI) GetProof(ctx context.Context, address common.Address, storageKeys []string, blockNrOrHash rpc.BlockNumberOrHash) (any, error) {
	if transformer, ok := b.b.Hooks().(hook.StateKeyTransformer); ok && len(storageKeys) > 0 {
		transformed := make([]string, len(storageKeys))
		for i, hexKey := range storageKeys {
			key, inputLen, err := decodeProofKey(hexKey)
			if err != nil {
				transformed[i] = hexKey
				continue
			}
			newKey := transformer.TransformStateKey(address, key)
			switch {
			case newKey == key:
				transformed[i] = hexKey
			case inputLen == common.HashLength:
				transformed[i] = hexutil.Encode(newKey[:])
			default:
				transformed[i] = hexutil.EncodeBig(newKey.Big())
			}
		}
		storageKeys = transformed
	}
	return b.BlockChainAPI.GetProof(ctx, address, storageKeys, blockNrOrHash)
}

// decodeProofKey mirrors libevm's internal ethapi.decodeHash so that key
// length and encoding match [ethapi.BlockChainAPI.GetProof].
func decodeProofKey(s string) (common.Hash, int, error) {
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		s = s[2:]
	}
	if len(s)&1 > 0 {
		s = "0" + s
	}
	b, err := hex.DecodeString(s)
	if err != nil || len(b) > common.HashLength {
		return common.Hash{}, 0, errors.New("invalid storage key")
	}
	return common.BytesToHash(b), len(b), nil
}

// minGasForArgs returns the minimum gas limit that the mempool accepts for a
// transaction built from args, or an error if it exceeds a gas limit that the
// caller provides.
func (b *backend) minGasForArgs(args ethapi.TransactionArgs) (hexutil.Uint64, error) {
	msg, err := args.ToMessage(0, nil)
	if err != nil {
		return 0, err
	}
	// The caller hasn't signed the transaction yet, so any field it didn't
	// provide is set to its maximum to avoid underestimating the size.
	maxU256 := (*hexutil.Big)(math.MaxBig256)
	nonce := uint64(math.MaxUint64)
	if args.Nonce != nil {
		nonce = uint64(*args.Nonce)
	}
	allowance := hexutil.Uint64(math.MaxUint64)
	// The embedded estimate treats a limit lower than [params.TxGas] as unset.
	// See https://github.com/ava-labs/libevm/blob/dbf7ede95a25d8dfbdadafe53822022cba222d71/eth/gasestimator/gasestimator.go#L59-L62
	if args.Gas != nil && uint64(*args.Gas) >= params.TxGas {
		allowance = *args.Gas
	}
	// A dynamic-fee tx is the largest supported type. Supporting any new tx
	// type may invalidate this.
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:    b.ChainConfig().ChainID,
		Nonce:      nonce,
		GasTipCap:  cmp.Or(args.MaxPriorityFeePerGas, args.GasPrice, maxU256).ToInt(),
		GasFeeCap:  cmp.Or(args.MaxFeePerGas, args.GasPrice, maxU256).ToInt(),
		Gas:        uint64(allowance),
		To:         msg.To,
		Value:      cmp.Or(args.Value, maxU256).ToInt(),
		Data:       msg.Data,
		AccessList: msg.AccessList,
		V:          big.NewInt(1),   // signature y-parity, 0 or 1
		R:          maxU256.ToInt(), // signature x-coordinate
		S:          maxU256.ToInt(), // signature proof value
	})
	minForBytes := hexutil.Uint64(b.MinGasForSize(tx.Size()))
	if minForBytes > allowance {
		return 0, fmt.Errorf("gas required (%d) exceeds allowance (%d)", minForBytes, allowance)
	}
	return minForBytes, nil
}

// tracerAPI serves the debug tracer APIs, routing each endpoint to a
// [tracers.API] over whichever backend supplies the state that endpoint
// expects. See this package's README for the full mapping and each backend's
// purpose.
type tracerAPI struct {
	*tracers.API
	tracerBackend *tracerBackend
	traceCall     *tracers.API
}

func newTracerAPI(b *backend) *tracerAPI {
	tb := &tracerBackend{b}
	return &tracerAPI{
		API:           tracers.NewAPI(tb),
		tracerBackend: tb,
		traceCall:     tracers.NewAPI(&traceCallBackend{tb}),
	}
}

// TraceCall shadows [tracers.API.TraceCall] to serve it from
// [traceCallBackend] instead.
func (a *tracerAPI) TraceCall(ctx context.Context, args ethapi.TransactionArgs, blockNrOrHash rpc.BlockNumberOrHash, config *tracers.TraceCallConfig) (any, error) {
	return a.traceCall.TraceCall(ctx, args, blockNrOrHash, config)
}

// Errors returned for malformed blocks.
var (
	ErrMissingBaseFee    = errors.New("missing base fee")
	ErrTxTypeUnsupported = errors.New("transaction type not supported")
)

// TraceBlock shadows [tracers.API.TraceBlock] to replace the caller-supplied
// block's worst-case base fee with the executed base fee before delegating. The
// block need not be canonical, but its parent MUST be.
//
// A synchronous (pre-SAE) block is traced with the base fee as supplied, which
// is the real fee paid by its transactions. For Cancun-active blocks, missing
// excess blob gas is treated as zero, yielding a blob base fee of 1 wei—this is
// a useful default because no Avalanche EVM chains support blobs. Conversely, a
// missing base fee would be suggestive of a possible error by the caller.
//
// Transaction types not accepted by consensus are also rejected by tracing.
func (a *tracerAPI) TraceBlock(ctx context.Context, buf hexutil.Bytes, config *tracers.TraceConfig) ([]*tracers.TxTraceResult, error) {
	block := new(types.Block)
	if err := rlp.DecodeBytes(buf, block); err != nil {
		return nil, fmt.Errorf("decoding block: %v", err)
	}
	if block.NumberU64() == 0 {
		return nil, errors.New("genesis is not traceable") // Copied from [tracers.TraceBlock]
	}
	for _, tx := range block.Transactions() {
		if worstcase.AcceptedTxTypes&(1<<tx.Type()) == 0 {
			return nil, fmt.Errorf("%w: %d", ErrTxTypeUnsupported, tx.Type())
		}
	}

	var (
		hdr = block.Header()
		cfg = a.tracerBackend.ChainConfig()
	)
	if cfg.IsCancun(hdr.Number, hdr.Time) && hdr.ExcessBlobGas == nil {
		hdr.ExcessBlobGas = new(uint64)
	}
	switch {
	case !hook.Synchronous(a.tracerBackend.Hooks(), hdr):
		parent, err := a.tracerBackend.restoreExecutedParent(ctx, block)
		if err != nil {
			return nil, fmt.Errorf("restoring parent block: %w", err)
		}
		// The parent's gas clock, advanced to the start of the block,
		// determines the executed base fee, so the supplied one is discarded.
		gasClock := parent.ExecutedByGasTime()
		gasClock.BeforeBlock(a.tracerBackend.Hooks().BlockTime(hdr))
		hdr.BaseFee = gasClock.BaseFee().ToBig()

	case cfg.IsLondon(hdr.Number) && hdr.BaseFee == nil:
		return nil, ErrMissingBaseFee
	}

	resealed := block.WithSeal(hdr)
	api := tracers.NewAPI(&suppliedHashBackend{
		tracerBackend: a.tracerBackend,
		supplied:      block,
		resealed:      resealed,
	})
	return tracers.TraceBlock(ctx, api, resealed, config)
}

// TraceBlockFromFile shadows [tracers.API.TraceBlockFromFile], which would
// otherwise call [tracers.API.TraceBlock] rather than [tracerAPI.TraceBlock].
func (a *tracerAPI) TraceBlockFromFile(ctx context.Context, file string, config *tracers.TraceConfig) ([]*tracers.TxTraceResult, error) {
	blob, err := os.ReadFile(file) //#nosec G304 -- Reading a caller-supplied file is the whole point.
	if err != nil {
		return nil, fmt.Errorf("reading file: %v", err)
	}
	return a.TraceBlock(ctx, blob, config)
}

var _ tracers.BlockHashOverrider = (*tracerBackend)(nil)

// tracerBackend adapts [backend] for the tracers API, faking headers to carry
// post-execution results and reporting canonical hashes for the faked blocks.
type tracerBackend struct {
	*backend
}

// StateAtBlock returns the state served by [backend.StateAtBlock] with the
// canonical child block's start-executing-block state changes already applied,
// because the block-tracing endpoints request the state that the child's
// transactions ran on.
//
//nolint:revive // General-purpose types lose the meaning of args if unused ones are removed
func (b *tracerBackend) StateAtBlock(ctx context.Context, block *types.Block, reexec uint64, base *state.StateDB, readOnly bool, preferDisk bool) (*state.StateDB, tracers.StateReleaseFunc, error) {
	num := rpc.BlockNumber(block.NumberU64() + 1) // #nosec G115 -- won't overflow for a while.
	child, err := b.backend.BlockByNumber(ctx, num)
	if err != nil {
		return nil, nil, fmt.Errorf("reading child block %d: %w", num, err)
	}
	if child == nil {
		// This backend only traces canonical blocks ([suppliedHashBackend]
		// serves the rest), so the child MUST exist.
		return nil, nil, fmt.Errorf("no canonical child of block %d", block.NumberU64())
	}
	return b.stateAtBlockWithChild(ctx, block.NumberU64(), child)
}

// stateAtBlockWithChild returns the parent's post-execution state with the
// child block's pre-transaction state changes applied.
func (b *tracerBackend) stateAtBlockWithChild(ctx context.Context, n uint64, child *types.Block) (*state.StateDB, tracers.StateReleaseFunc, error) {
	sdb, parentBlock, err := b.backend.stateAtBlock(ctx, n)
	if err != nil {
		return nil, nil, err
	}
	block, err := b.NewBlock(child, parentBlock, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("constructing SAE block: %v", err)
	}

	// TODO(JonathanOppenheimer): once libevm's tracer APIs apply the EIP-4788
	// beacon root (already fixed upstream in geth), it will be applied twice,
	// so we should drop it here.
	_, err = saexec.Execute(
		block,
		sdb,
		b.Hooks(),
		b.ChainConfig(),
		b.ChainContext(),
		b.Logger(),
		saexec.WithMaxNumTxs(0),
		saexec.SkipEndOfBlockOps(),
	)
	if err != nil {
		return nil, nil, err
	}
	return sdb, noopRelease, nil
}

// StateAtTransaction returns the state served by [backend.StateAtTransaction]
// with the provided block overridden by the stored one, because the faked
// header this backend serves MUST NOT reach the replay's hooks.
func (b *tracerBackend) StateAtTransaction(ctx context.Context, block *types.Block, txIndex int, reexec uint64) (*core.Message, vm.BlockContext, *state.StateDB, tracers.StateReleaseFunc, error) {
	var bCtx vm.BlockContext
	num := rpc.BlockNumber(block.NumberU64()) // #nosec G115 -- won't overflow for a while.
	stored, err := b.backend.BlockByNumber(ctx, num)
	if err != nil {
		return nil, bCtx, nil, nil, fmt.Errorf("reading block %d: %w", num, err)
	}
	if stored == nil {
		// This backend only traces canonical blocks, so it MUST exist.
		return nil, bCtx, nil, nil, fmt.Errorf("no canonical block %d", num)
	}
	return b.backend.StateAtTransaction(ctx, stored, txIndex, reexec)
}

// BlockHash returns the block's canonical hash, which differs from
// block.Hash() because the blocks served by this backend carry faked headers.
func (b *tracerBackend) BlockHash(block *types.Block) common.Hash {
	num := block.NumberU64()
	hash := rawdb.ReadCanonicalHash(b.DB(), num)
	if hash == (common.Hash{}) {
		b.Logger().Error("missing canonical hash override for block",
			zap.Uint64("block_height", num),
		)
		return block.Hash()
	}
	return hash
}

// BlockByHash is the same as [backend.BlockByHash] but with a faked header
// carrying post-execution results.
func (b *tracerBackend) BlockByHash(ctx context.Context, hash common.Hash) (*types.Block, error) {
	return b.blockWithExecutedHeader(ctx, rpc.BlockNumberOrHashWithHash(hash, true /* canonical */))
}

// BlockByNumber is the same as [backend.BlockByNumber] but with a faked header
// carrying post-execution results.
func (b *tracerBackend) BlockByNumber(ctx context.Context, n rpc.BlockNumber) (*types.Block, error) {
	return b.blockWithExecutedHeader(ctx, rpc.BlockNumberOrHashWithNumber(n))
}

func (b *tracerBackend) blockWithExecutedHeader(ctx context.Context, nOrHash rpc.BlockNumberOrHash) (*types.Block, error) {
	bl, err := b.restoreExecutedBlock(ctx, nOrHash)
	if err != nil {
		return nil, err
	}
	return bl.EthBlock().WithSeal(executedHeader(bl)), nil
}

// executedHeader returns the block's header faked to carry post-execution
// results, mimicking a synchronous block. The API implementations can then
// source the state root and base fee from header fields. The faked header
// hashes to the wrong value, which [tracerBackend.BlockHash] corrects.
func executedHeader(bl *blocks.Block) *types.Header {
	hdr := bl.Header()
	hdr.Root = bl.PostExecutionStateRoot()
	hdr.BaseFee = bl.ExecutedBaseFee().ToBig()
	return hdr
}

// suppliedHashBackend is a per-trace [tracerBackend] for the caller-supplied
// block re-sealed by [tracerAPI.TraceBlock]. The block MAY be non-canonical.
type suppliedHashBackend struct {
	*tracerBackend
	supplied *types.Block
	resealed *types.Block
}

// BlockHash returns the hash the caller supplied for the re-sealed block and
// the canonical hash for every other block.
func (b *suppliedHashBackend) BlockHash(block *types.Block) common.Hash {
	if block.Hash() == b.resealed.Hash() {
		return b.supplied.Hash()
	}
	return b.tracerBackend.BlockHash(block)
}

// StateAtBlock returns the parent's post-execution state with the supplied
// block's start-executing-block changes applied. The hooks see the block as
// supplied, not as re-sealed, so tracing a canonical block by RLP matches
// tracing it by number.
//
//nolint:revive // General-purpose types lose the meaning of args if unused ones are removed
func (b *suppliedHashBackend) StateAtBlock(ctx context.Context, parent *types.Block, reexec uint64, base *state.StateDB, readOnly bool, preferDisk bool) (*state.StateDB, tracers.StateReleaseFunc, error) {
	return b.stateAtBlockWithChild(ctx, parent.NumberU64(), b.supplied)
}

// traceCallBackend is [tracerBackend] except that StateAtBlock excludes the
// child block's start-executing-block changes. debug_traceCall is expected to
// behave as if it is executing immediately after the requested block.
type traceCallBackend struct {
	*tracerBackend
}

func (b *traceCallBackend) StateAtBlock(ctx context.Context, block *types.Block, reexec uint64, base *state.StateDB, readOnly bool, preferDisk bool) (*state.StateDB, tracers.StateReleaseFunc, error) {
	return b.tracerBackend.backend.StateAtBlock(ctx, block, reexec, base, readOnly, preferDisk)
}
