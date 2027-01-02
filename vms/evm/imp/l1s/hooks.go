// SPDX-License-Identifier: BUSL-1.1
// Copyright (C) 2026, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package l1s

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/libevm"
	"github.com/ava-labs/libevm/params"
	"github.com/ava-labs/libevm/trie"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/graft/evm/acp226"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/commontype"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/plugin/evm/customtypes"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/vms/components/gas"
	"github.com/ava-labs/avalanchego/vms/evm/gastime"
	"github.com/ava-labs/avalanchego/vms/evm/hook"
	"github.com/ava-labs/avalanchego/vms/evm/imp/blackhole"
	"github.com/ava-labs/avalanchego/vms/evm/imp/blockdelay"
	"github.com/ava-labs/avalanchego/vms/evm/imp/dynamic"
	"github.com/ava-labs/avalanchego/vms/evm/imp/l1s/hookadaptor"
	"github.com/ava-labs/avalanchego/vms/evm/imp/saeheader"
	"github.com/ava-labs/avalanchego/x/blockdb"

	legacy "github.com/ava-labs/avalanchego/graft/subnet-evm/core"
	l1params "github.com/ava-labs/avalanchego/graft/subnet-evm/params"
	saetypes "github.com/ava-labs/avalanchego/vms/evm/types"
)

var _ hookadaptor.Points = (*hooks)(nil)

// hooks are the L1-specific [hookadaptor.Points].
type hooks struct {
	builder

	chainConfig *params.ChainConfig
}

func newHooks(
	ctx *snow.Context,
	c *params.ChainConfig,
	now func() time.Time,
	desiredDelay *dynamic.DelayExponent,
) *hooks {
	return &hooks{
		builder: builder{
			ctx:          ctx,
			now:          now,
			desiredDelay: desiredDelay,
		},
		chainConfig: c,
	}
}

func (h *hooks) BlockRebuilderFrom(b *types.Block) (hookadaptor.BlockBuilder, error) {
	header := b.Header()
	now := blockTime(header)
	return &builder{
		ctx: h.ctx,
		now: func() time.Time {
			return now
		},
		// Voting for the block's own delay reproduces it, because
		// [dynamic.DelayExponent.Toward] stays within the per-block cap.
		desiredDelay: (*dynamic.DelayExponent)(customtypes.GetHeaderExtra(header).MinDelayExcess),
	}, nil
}

func (h *hooks) ExecutionResultsDB(dataDir string) (saetypes.ExecutionResults, error) {
	db, err := blockdb.New(
		blockdb.DefaultConfig().WithDir(dataDir),
		h.ctx.Log,
	)
	if err != nil {
		return saetypes.ExecutionResults{}, fmt.Errorf("creating execution results db: %w", err)
	}
	return saetypes.ExecutionResults{
		HeightIndex: db,
	}, nil
}

func (*hooks) GasConfigAfter(*types.Header) (gas.Gas, gastime.GasPriceConfig) {
	// TODO: Derive the gas target and price config from the ACP-224 fee
	// config. Until then, use its default target.
	target := gas.Gas(commontype.DefaultGasPriceConfig().TargetGas)
	return target, gastime.GasPriceConfig{
		TargetToExcessScaling: gastime.DefaultTargetToExcessScaling,
		MinPrice:              gastime.DefaultMinPrice,
	}
}

func (*hooks) SettledBy(h *types.Header) *hook.Settled {
	// The genesis block is always synchronous, even if it includes markers.
	if h.Number.Sign() == 0 {
		return nil
	}
	he := customtypes.GetHeaderExtra(h)
	if he.SettledHeight == nil ||
		he.SettledGasUnix == nil ||
		he.SettledGasNumerator == nil ||
		he.SettledExcess == nil {
		return nil
	}
	return &hook.Settled{
		Height:       *he.SettledHeight,
		GasUnix:      *he.SettledGasUnix,
		GasNumerator: gas.Gas(*he.SettledGasNumerator),
		Excess:       gas.Gas(*he.SettledExcess),
	}
}

// BlockTime returns the canonical wall-clock time of a block.
func (*hooks) BlockTime(h *types.Header) time.Time {
	return blockTime(h)
}

func blockTime(h *types.Header) time.Time {
	return saeheader.Time(h.Time, customtypes.HeaderTimeMilliseconds(h))
}

// delayExponent returns h's ACP-226 minimum block delay exponent.
func delayExponent(h *types.Header) dynamic.DelayExponent {
	return blockdelay.Exponent(customtypes.GetHeaderExtra(h).MinDelayExcess)
}

func (*hooks) VerifyBlockSyntax(*types.Block) error {
	// L1 VM has no extra block body fields.
	return nil
}

func (*hooks) CanExecuteTransaction(common.Address, *common.Address, libevm.StateReader) error {
	// TODO: Enforce the transaction allowlist and block list precompiles.
	return nil
}

// StartExecutingBlock applies the precompile and state upgrades that activate at b.
func (h *hooks) StartExecutingBlock(_ params.Rules, sdb *state.StateDB, parent *types.Header, b *types.Block) error {
	var (
		parentTime  = new(parent.Time)
		currentTime = b.Time()
		number      = b.Number()
	)

	if err := legacy.ApplyPrecompileActivations(
		h.chainConfig,
		parentTime,
		legacy.NewBlockContext(number, currentTime),
		sdb,
	); err != nil {
		return err
	}

	configExtra := l1params.GetExtra(h.chainConfig)
	for _, upgrade := range configExtra.GetActivatingStateUpgrades(parentTime, currentTime) {
		h.ctx.Log.Info("Applying state upgrade",
			zap.Stringers("accounts", slices.Collect(maps.Keys(upgrade.Accounts))),
			zap.Uint64("block_time", currentTime),
			zap.Uint64("block_height", number.Uint64()),
		)
		upgrade.Apply(h.chainConfig, sdb, number)
	}

	return nil
}

func (*hooks) FinishExecutingBlock(*state.StateDB, *types.Block, types.Receipts) error {
	return nil
}

func (*hooks) AfterExecutingBlock(*types.Block, types.Receipts) error {
	// TODO: Store the Warp messages sent by the block.
	return nil
}

var _ hookadaptor.BlockBuilder = (*builder)(nil)

type builder struct {
	ctx *snow.Context
	now func() time.Time
	// desiredDelay is this node's ACP-226 minimum block delay vote; nil
	// follows the parent.
	desiredDelay *dynamic.DelayExponent
}

var errBelowMinBlockDelay = errors.New("block time below the ACP-226 minimum block delay")

// See [hook.BlockBuilder.BuildHeader] for which fields MUST or MAY be set in
// the returned header.
func (b *builder) BuildHeader(parent *types.Header) (*types.Header, error) {
	now := b.now()
	de := delayExponent(parent)
	parentTime := blockTime(parent)
	if minTime := parentTime.Add(de.DelayDuration()); now.Before(minTime) {
		return nil, fmt.Errorf("%w: block time %s is before the minimum %s (parent %s + %s)",
			errBelowMinBlockDelay, now, minTime, parentTime, de.DelayDuration())
	}
	minDelayExcess := acp226.DelayExcess(de.Toward(b.desiredDelay))

	nowMS := uint64(now.UnixMilli()) //#nosec G115 -- Known non-negative
	return customtypes.WithHeaderExtra(
		&types.Header{
			ParentHash: parent.Hash(),
			// TODO: Support fee recipients and the reward manager precompile.
			Coinbase:         blackhole.Address,
			Difficulty:       big.NewInt(1),
			Number:           new(big.Int).Add(parent.Number, common.Big1),
			Time:             nowMS / 1000,
			BlobGasUsed:      new(uint64),
			ExcessBlobGas:    new(uint64),
			ParentBeaconRoot: new(common.Hash),
		},
		&customtypes.HeaderExtra{
			// BlockGasCost has been set to 0 since the Granite upgrade.
			BlockGasCost:     big.NewInt(0),
			TimeMilliseconds: &nowMS,
			MinDelayExcess:   &minDelayExcess,
		},
	), nil
}

var errEmptyBlock = errors.New("empty block")

func (*builder) BuildBlock(
	header *types.Header,
	_ *block.Context,
	txs []*types.Transaction,
	receipts []*types.Receipt,
	settled hook.Settled,
) (*types.Block, error) {
	if len(txs) == 0 {
		return nil, errEmptyBlock
	}

	// TODO: Include the Warp predicate results.

	// Encode the settled block marker into the header so [hooks.SettledBy] can recover it.
	he := customtypes.GetHeaderExtra(header)
	he.SettledHeight = &settled.Height
	he.SettledGasUnix = &settled.GasUnix
	he.SettledGasNumerator = (*uint64)(&settled.GasNumerator)
	he.SettledExcess = (*uint64)(&settled.Excess)

	return types.NewBlock(
		header,
		txs,
		nil, // uncles
		receipts,
		trie.NewStackTrie(nil),
	), nil
}
