// SPDX-License-Identifier: BUSL-1.1
// Copyright (C) 2026, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package l1s

import (
	"context"
	"encoding/json"
	"maps"
	"math/big"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/math"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/graft/evm/acp226"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/params/extras"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/plugin/evm"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/plugin/evm/customtypes"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/nativeminter"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/stateupgrade"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/snow/snowtest"
	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/upgrade/upgradetest"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/utils/set"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/imp/dynamic"
	"github.com/ava-labs/avalanchego/vms/evm/imp/vmtest"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"

	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
	ethparams "github.com/ava-labs/libevm/params"
)

func TestMain(m *testing.M) {
	evm.RegisterAllLibEVMExtras()
	goleak.VerifyTestMain(m, saetest.GoleakOptions()...)
}

var _ saetest.Peer = (*SUT)(nil)

// SUT is the system under test for the L1 [VM]. It bundles the [VM] itself and
// an [ethclient.Client] connected to an in-process [httptest.Server].
type SUT struct {
	*VM
	*vmtest.SUT
}

type (
	sutConfig struct {
		genesis          core.Genesis
		upgrades         extras.UpgradeConfig
		vmConfig         config
		clock            *saetest.Clock
		state            snow.State
		skipRPCTransport bool
	}
	sutOption = options.Option[sutConfig]
)

// withoutRPCTransport skips the SUT's real HTTP/WebSocket transport. Required
// under testing/synctest, where real sockets never reach a durable block. The
// resulting SUT has no [SUT.EthClient].
func withoutRPCTransport() sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.skipRPCTransport = true
	})
}

// withState controls the consensus state the SUT's VM is left in after
// initialization. Defaults to [snow.NormalOp]. Note that any RPCs will not be
// available until the node is bootstrapping.
func withState(state snow.State) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.state = state
	})
}

// withCommitInterval sets the interval at which trie roots are persisted.
func withCommitInterval(n uint64) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.CommitInterval = n
	})
}

// withStateSyncEnabled sets [config.StateSyncEnabled], which defaults to false.
func withStateSyncEnabled() sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.StateSyncEnabled = true
	})
}

func withMaxAllocFor(addrs ...common.Address) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		maps.Copy(c.genesis.Alloc, saetest.MaxAllocFor(addrs...))
	})
}

func withAccount(addr common.Address, acc types.Account) sutOption {
	if acc.Balance == nil {
		acc.Balance = big.NewInt(0)
	}
	return options.Func[sutConfig](func(c *sutConfig) {
		c.genesis.Alloc[addr] = acc
	})
}

var testStartTime = upgrade.InitiallyActiveTime.Add(time.Duration(acp226.InitialDelayExcess.Delay()) * time.Millisecond)

// withVMTime sets the clock used by the VM and returns it so that tests can
// control it. The option MAY be passed to multiple SUTs so that they share the
// clock.
func withVMTime(startTime time.Time) (sutOption, *saetest.Clock) {
	c := saetest.NewClock(startTime, time.Millisecond)
	opt := options.Func[sutConfig](func(cfg *sutConfig) {
		cfg.clock = c
	})
	return opt, c
}

// withMinDelayTarget sets the ACP-226 minimum block delay (ms) the VM votes
// for; nil is no vote.
func withMinDelayTarget(ms *uint64) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.MinDelayTarget = ms
	})
}

// newSUT returns a new SUT in the configured [snow.State], which defaults to
// [snow.NormalOp]. The returned context is cancelled if the VM logs an error.
func newSUT(tb testing.TB, opts ...sutOption) (context.Context, *SUT) {
	tb.Helper()

	cfg := options.ApplyTo(&sutConfig{
		genesis:  *testGenesis(),
		vmConfig: defaultConfig(),
		clock:    saetest.NewClock(testStartTime, time.Millisecond),
		state:    snow.NormalOp,
	}, opts...)
	vm := &VM{
		now: cfg.clock.Now,
	}

	snowCtx := snowtest.Context(tb, ids.GenerateTestID())
	snowCtx.ChainDataDir = tb.TempDir()
	snowCtx.NodeID = ids.GenerateTestNodeID() // peers MUST be distinguishable
	snowCtx.NetworkUpgrades = upgradetest.GetConfig(upgrade.Latest)
	log := loggingtest.New(tb, logging.Debug)
	snowCtx.Log = log

	genesisBytes, err := json.Marshal(cfg.genesis)
	require.NoErrorf(tb, err, "json.Marshal(%T)", cfg.genesis)
	upgradeBytes, err := json.Marshal(cfg.upgrades)
	require.NoErrorf(tb, err, "json.Marshal(%T)", cfg.upgrades)
	configBytes, err := json.Marshal(cfg.vmConfig)
	require.NoErrorf(tb, err, "json.Marshal(%T)", cfg.vmConfig)

	appSender := saetest.NewSender(tb, set.Of(snowCtx.NodeID))

	ctx := log.CancelOnError(tb.Context())
	vmSUT, err := vmtest.New(ctx, tb, vm, snowCtx, vmtest.Config{
		DB:                memdb.New(),
		Genesis:           genesisBytes,
		Upgrades:          upgradeBytes,
		Config:            configBytes,
		Sender:            appSender,
		State:             cfg.state,
		SkipRPCTransport:  cfg.skipRPCTransport,
		Clock:             cfg.clock,
		EarliestBuildTime: earliestBuildTime,
	})
	require.NoError(tb, err, "vmtest.New()")
	sut := &SUT{
		VM:  vm,
		SUT: vmSUT,
	}

	appSender.Start(tb, sut)
	return ctx, sut
}

// TestTransfer builds blocks on one SUT and verifies them on another, which
// MUST rebuild the blocks from their headers.
func TestTransfer(t *testing.T) {
	wallet := saetest.NewUNSAFEWallet(t, 1, types.LatestSignerForChainID(big.NewInt(testChainID)))
	sender := wallet.Addresses()[0]
	timeOpt, clock := withVMTime(testStartTime)
	var (
		ctx, builder = newSUT(t, withMaxAllocFor(sender), timeOpt)
		_, verifier  = newSUT(t, withMaxAllocFor(sender), timeOpt)
	)

	recipient := common.Address{2}
	const value = 42
	transfer := func() (built, parsed *blocks.Block) {
		t.Helper()

		tx := wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:        &recipient,
			Value:     big.NewInt(value),
			Gas:       ethparams.TxGas,
			GasTipCap: big.NewInt(1),
			GasFeeCap: big.NewInt(1_000 * ethparams.GWei),
		})
		require.NoErrorf(t, builder.EthClient().SendTransaction(ctx, tx), "%T.SendTransaction()", builder.EthClient())
		builder.WaitForPendingTxs(ctx, t, tx)

		blk := builder.BuildVerifyAccept(ctx, t)
		// Advancing the clock ensures that the verifier can't rely on it
		// matching the builder's.
		clock.Advance(time.Second)
		parsed = verifier.ParseVerifyAccept(ctx, t, blk)
		for _, b := range []*blocks.Block{blk, parsed} {
			require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
		}
		return blk, parsed
	}

	first, _ := transfer()
	for _, sut := range []*SUT{builder, verifier} {
		assert.Equal(t, *uint256.NewInt(value), sut.Balance(t, recipient), "balance(recipient) after first transfer")
	}

	clock.AdvanceToSettle(ctx, t, first)
	built, parsed := transfer()
	for _, sut := range []*SUT{builder, verifier} {
		assert.Equal(t, *uint256.NewInt(2 * value), sut.Balance(t, recipient), "balance(recipient) after second transfer")
	}
	for _, b := range []*blocks.Block{built, parsed} {
		settled := b.LastSettled()
		require.NotNilf(t, settled, "%T.LastSettled()", b)
		assert.Equal(t, first.Height(), settled.Height(), "%T.LastSettled().Height()", b)
	}
}

// TestMinGasConsumptionFloor asserts that the L1 VM charges the ACP-194 gas
// floor of max(actualGasUsed, ceil(gasLimit/2)).
func TestMinGasConsumptionFloor(t *testing.T) {
	wallet := saetest.NewUNSAFEWallet(t, 1, types.LatestSignerForChainID(big.NewInt(testChainID)))
	sender := wallet.Addresses()[0]
	ctx, sut := newSUT(t, withMaxAllocFor(sender))

	const highLimit = 100_000
	tests := []struct {
		name        string
		gasLimit    uint64
		wantGasUsed uint64
	}{
		{
			name:        "low_usage_charged_floor",
			gasLimit:    highLimit,
			wantGasUsed: highLimit / 2,
		},
		{
			name:        "usage_above_floor_charged_actual",
			gasLimit:    ethparams.TxGas,
			wantGasUsed: ethparams.TxGas,
		},
	}

	txs := make([]*types.Transaction, len(tests))
	for i, tt := range tests {
		txs[i] = wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:        &common.Address{1},
			Gas:       tt.gasLimit,
			GasTipCap: big.NewInt(1),
			GasFeeCap: big.NewInt(1_000 * ethparams.GWei),
		})
		require.NoErrorf(t, sut.EthClient().SendTransaction(ctx, txs[i]), "%T.SendTransaction(%s)", sut.EthClient(), tt.name)
	}
	sut.WaitForPendingTxs(ctx, t, txs...)

	blk := sut.BuildVerifyAccept(ctx, t)
	require.NoErrorf(t, blk.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", blk)
	receipts := blk.Receipts()
	require.Lenf(t, receipts, len(tests), "%T.Receipts()", blk)

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, txs[i].Hash(), receipts[i].TxHash, "receipt TxHash")
			assert.Equal(t, tt.wantGasUsed, receipts[i].GasUsed, "receipt GasUsed")
		})
	}
}

// TestPrecompileActivation asserts that a precompile upgrade activates at the
// time configured in the upgrade config.
func TestPrecompileActivation(t *testing.T) {
	const upgradeOffset = 10
	upgradeTime := time.Unix(int64(testGenesisTime)+upgradeOffset, 0) //#nosec G115 -- Won't overflow
	upgradeUnix := testGenesisTime + upgradeOffset

	var (
		recipient = common.Address{'r', 'e', 'c', 'i', 'p', 'i', 'e', 'n', 't'}
		amount    = uint256.NewInt(42)
	)
	wallet := saetest.NewUNSAFEWallet(t, 1, types.LatestSignerForChainID(big.NewInt(testChainID)))
	timeOpt, _ := withVMTime(upgradeTime)
	ctx, sut := newSUT(t,
		withMaxAllocFor(wallet.Addresses()...),
		timeOpt,
		withUpgrades(extras.UpgradeConfig{
			PrecompileUpgrades: []extras.PrecompileUpgrade{{
				Config: nativeminter.NewConfig(&upgradeUnix, nil, nil, nil, map[common.Address]*math.HexOrDecimal256{
					recipient: (*math.HexOrDecimal256)(amount.ToBig()),
				}),
			}},
		}),
	)

	// tx is unrelated, but block can't be empty.
	tx := wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        &common.Address{1},
		Gas:       ethparams.TxGas,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(1_000 * ethparams.GWei),
	})
	require.NoErrorf(t, sut.EthClient().SendTransaction(ctx, tx), "%T.SendTransaction()", sut.EthClient())
	sut.WaitForPendingTxs(ctx, t, tx)

	activating := sut.BuildVerifyAccept(ctx, t)
	require.NoErrorf(t, activating.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", activating)

	require.Equal(t, upgradeUnix, activating.Header().Time, "block time MUST activate the precompile")
	assert.Equal(t, *amount, sut.Balance(t, recipient), "balance(recipient) after activating block")
}

// newTransfer returns a minimal transfer signed by wallet's first account.
func newTransfer(tb testing.TB, wallet *saetest.Wallet) *types.Transaction {
	tb.Helper()

	return wallet.SetNonceAndSign(tb, 0, &types.DynamicFeeTx{
		To:        &common.Address{1},
		Gas:       ethparams.TxGas,
		GasFeeCap: big.NewInt(1_000 * ethparams.GWei),
		GasTipCap: big.NewInt(1),
	})
}

func TestVerifyRejectsBlockTimeBelowMinDelay(t *testing.T) {
	wallet := saetest.NewUNSAFEWallet(t, 1, types.LatestSignerForChainID(big.NewInt(testChainID)))
	ctx, sut := newSUT(t, withMaxAllocFor(wallet.Addresses()...))

	sut.SendTx(ctx, t, newTransfer(t, wallet))
	parent := sut.BuildVerifyAccept(ctx, t)
	sut.SendTx(ctx, t, newTransfer(t, wallet))
	child := sut.BuildVerify(ctx, t, parent.ID())

	earlyMS := uint64(earliestBuildTime(parent).UnixMilli()) - 1
	err := sut.VerifyTampered(ctx, t, child, func(hdr *types.Header) {
		hdr.Time = earlyMS / 1000
		customtypes.GetHeaderExtra(hdr).TimeMilliseconds = &earlyMS
	})
	require.ErrorIsf(t, err, errBelowMinBlockDelay, "%T.VerifyBlock() (block below the ACP-226 minimum delay)", sut.VM)
}

// TestWaitForEventMinDelayPacing asserts that [VM.WaitForEvent] doesn't report
// a pending tx until the preferred block's ACP-226 minimum delay has elapsed.
func TestWaitForEventMinDelayPacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// This test MUST NOT build or execute blocks. Doing so can trigger a
		// libevm shutdown leak that [saetest.GoleakOptions] ignores, and a
		// leaked goroutine deadlocks the synctest bubble.
		wallet := saetest.NewUNSAFEWallet(t, 1, types.LatestSignerForChainID(big.NewInt(testChainID)))
		timeOpt, _ := withVMTime(upgrade.InitiallyActiveTime)
		ctx, sut := newSUT(t, withMaxAllocFor(wallet.Addresses()...), timeOpt, withoutRPCTransport())

		sut.SendTx(ctx, t, newTransfer(t, wallet))

		start := time.Now()
		got, err := sut.WaitForEvent(ctx)
		require.NoErrorf(t, err, "%T.WaitForEvent()", sut.VM)
		require.Equalf(t, snowcommon.PendingTxs, got, "%T.WaitForEvent()", sut.VM)
		require.Equalf(t, dynamic.InitialDelayExponent.DelayDuration(), time.Since(start), "%T.WaitForEvent() blocking duration", sut.VM)
	})
}

// TestDynamicMinDelayExcess asserts that each built block's MinDelayExcess
// moves from its parent's toward the builder's ACP-226 vote, and that a node
// that doesn't vote accepts the blocks.
func TestDynamicMinDelayExcess(t *testing.T) {
	const maxDiff = 200 // ACP-226 per-block cap
	tests := []struct {
		name    string
		desired *uint64
		want    []dynamic.DelayExponent
	}{
		{
			name: "no_vote",
			want: []dynamic.DelayExponent{
				dynamic.InitialDelayExponent,
				dynamic.InitialDelayExponent,
			},
		},
		{
			name:    "vote_up_capped",
			desired: new(uint64(4000)), // above the 2000ms initial delay
			want: []dynamic.DelayExponent{
				dynamic.InitialDelayExponent + maxDiff,
				dynamic.InitialDelayExponent + 2*maxDiff,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wallet := saetest.NewUNSAFEWallet(t, 1, types.LatestSignerForChainID(big.NewInt(testChainID)))
			timeOpt, clock := withVMTime(testStartTime)
			opts := []sutOption{withMaxAllocFor(wallet.Addresses()...), timeOpt}
			var (
				ctx, builder = newSUT(t, append(opts, withMinDelayTarget(tt.desired))...)
				_, verifier  = newSUT(t, opts...)
			)

			for _, want := range tt.want {
				builder.SendTx(ctx, t, newTransfer(t, wallet))
				builder.WaitForPendingTxs(ctx, t)
				blk := builder.BuildVerifyAccept(ctx, t)
				verifier.ParseVerifyAccept(ctx, t, blk)

				he := customtypes.GetHeaderExtra(blk.Header())
				require.NotNilf(t, he.MinDelayExcess, "block %d %T.MinDelayExcess", blk.Height(), he)
				got := dynamic.DelayExponent(*he.MinDelayExcess)
				assert.Equalf(t, want, got, "block %d %T.MinDelayExcess", blk.Height(), he)
				clock.Advance(got.DelayDuration())
			}
		})
	}
}

// TestStateUpgradeApplied asserts that a state upgrade activating in a block is
// applied before that block's transactions are executed.
func TestStateUpgradeApplied(t *testing.T) {
	const upgradeOffset = 10
	upgradeTime := time.Unix(int64(testGenesisTime)+upgradeOffset, 0) //#nosec G115 -- Won't overflow
	upgradeUnix := testGenesisTime + upgradeOffset

	var (
		upgradeAddr = common.Address{'t', 'a', 'r', 'g', 'e', 't'}
		marker      = []byte("upgraded")
		code        = saetest.LogTopOfStackAfter(saetest.Push(t, marker))
	)
	wallet := saetest.NewUNSAFEWallet(t, 1, types.LatestSignerForChainID(big.NewInt(testChainID)))
	timeOpt, _ := withVMTime(upgradeTime)
	ctx, sut := newSUT(t,
		withMaxAllocFor(wallet.Addresses()...),
		timeOpt,
		withUpgrades(extras.UpgradeConfig{
			StateUpgrades: []stateupgrade.Block{{
				Timestamp: &upgradeUnix,
				Accounts: map[common.Address]stateupgrade.Account{
					upgradeAddr: {Code: code},
				},
			}},
		}),
	)

	tx := wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        &upgradeAddr,
		Gas:       100_000,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(1_000 * ethparams.GWei),
	})
	require.NoErrorf(t, sut.EthClient().SendTransaction(ctx, tx), "%T.SendTransaction()", sut.EthClient())
	sut.WaitForPendingTxs(ctx, t, tx)

	blk := sut.BuildVerifyAccept(ctx, t)
	require.Equal(t, upgradeUnix, blk.Header().Time, "block time MUST activate the state upgrade")
	require.NoErrorf(t, blk.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", blk)

	receipts := blk.Receipts()
	require.Lenf(t, receipts, 1, "%T.Receipts()", blk)
	r := receipts[0]
	require.Equal(t, types.ReceiptStatusSuccessful, r.Status, "receipt status")
	require.Len(t, r.Logs, 1, "receipt logs")
	log := r.Logs[0]
	assert.Equal(t, upgradeAddr, log.Address, "log address")
	assert.Equal(t, []common.Hash{common.BytesToHash(marker)}, log.Topics, "log topics")
}
