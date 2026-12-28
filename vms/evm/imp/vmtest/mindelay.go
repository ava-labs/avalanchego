// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package vmtest

import (
	"math/big"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/vms/evm/imp/dynamic"
	"github.com/ava-labs/avalanchego/vms/evm/imp/vmconfig"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"

	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
	ethparams "github.com/ava-labs/libevm/params"
)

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

// testVerifyRejectsBlockTimeBelowMinDelay asserts that the VM rejects a block
// built before its parent's ACP-226 minimum delay has elapsed.
func testVerifyRejectsBlockTimeBelowMinDelay(t *testing.T, chain Chain) {
	wallet := saetest.NewUNSAFEWallet(t, 1, chain.Signer())
	ctx, sut := chain.NewSUT(t, WithMaxAllocFor(wallet.Addresses()...))

	sut.SendTx(ctx, t, newTransfer(t, wallet))
	parent := sut.BuildVerifyAccept(ctx, t)
	sut.SendTx(ctx, t, newTransfer(t, wallet))
	child := sut.BuildVerify(ctx, t, parent.ID())

	earlyMS := uint64(chain.EarliestBuildTime(parent).UnixMilli()) - 1 //#nosec G115 -- Known non-negative
	err := sut.VerifyTampered(ctx, t, child, func(hdr *types.Header) {
		hdr.Time = earlyMS / 1000
		chain.SetTimeMilliseconds(hdr, earlyMS)
	})
	require.ErrorIsf(t, err, chain.ErrBelowMinBlockDelay(), "%T.VerifyBlock() (block below the ACP-226 minimum delay)", sut)
}

// testWaitForEventMinDelayPacing asserts that [VM.WaitForEvent] doesn't report
// a pending tx until the preferred block's ACP-226 minimum delay has elapsed.
func testWaitForEventMinDelayPacing(t *testing.T, chain Chain) {
	synctest.Test(t, func(t *testing.T) {
		// This test MUST NOT build or execute blocks. Doing so can trigger a
		// libevm shutdown leak that [saetest.GoleakOptions] ignores, and a
		// leaked goroutine deadlocks the synctest bubble.
		wallet := saetest.NewUNSAFEWallet(t, 1, chain.Signer())
		timeOpt, _ := WithVMTime(upgrade.InitiallyActiveTime)
		ctx, sut := chain.NewSUT(t, WithMaxAllocFor(wallet.Addresses()...), timeOpt, WithoutRPCTransport())

		sut.SendTx(ctx, t, newTransfer(t, wallet))

		start := time.Now()
		got, err := sut.WaitForEvent(ctx)
		require.NoErrorf(t, err, "%T.WaitForEvent()", sut)
		require.Equalf(t, snowcommon.PendingTxs, got, "%T.WaitForEvent()", sut)
		require.Equalf(t, dynamic.InitialDelayExponent.DelayDuration(), time.Since(start), "%T.WaitForEvent() blocking duration", sut)
	})
}

// testDynamicMinDelayExcess asserts that each built block's MinDelayExcess
// moves from its parent's toward the builder's ACP-226 vote, and that a node
// that doesn't vote accepts the blocks.
func testDynamicMinDelayExcess(t *testing.T, chain Chain) {
	tests := []struct {
		name    string
		desired *uint64
	}{
		{
			name: "no_vote",
		},
		{
			name:    "vote_up",
			desired: new(uint64(4000)), // above the 2000ms initial delay
		},
		{
			name:    "vote_down",
			desired: new(uint64(1000)), // below the 2000ms initial delay
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wallet := saetest.NewUNSAFEWallet(t, 1, chain.Signer())
			timeOpt, _ := WithVMTime(upgrade.InitiallyActiveTime.Add(dynamic.InitialDelayExponent.DelayDuration()))
			opts := []SUTOption{WithMaxAllocFor(wallet.Addresses()...), timeOpt}
			var (
				ctx, builder = chain.NewSUT(t, append(opts, WithMinDelayTarget(tt.desired))...)
				_, verifier  = chain.NewSUT(t, opts...)
			)

			desired := vmconfig.Config{MinDelayTarget: tt.desired}.DesiredDelayExponent()
			want := dynamic.InitialDelayExponent
			for range 2 {
				builder.SendTx(ctx, t, newTransfer(t, wallet))
				builder.WaitForPendingTxs(ctx, t)
				blk := builder.BuildVerifyAccept(ctx, t)
				verifier.ParseVerifyAccept(ctx, t, blk)

				want = want.Toward(desired)
				got := chain.MinDelayExcess(blk.Header())
				require.NotNilf(t, got, "block %d %T.MinDelayExcess", blk.Height(), blk.Header())
				assert.Equalf(t, want, dynamic.DelayExponent(*got), "block %d %T.MinDelayExcess", blk.Height(), blk.Header())
			}
		})
	}
}
