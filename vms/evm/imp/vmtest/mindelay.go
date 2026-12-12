// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package vmtest

import (
	"context"
	"math/big"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/evm/acp226"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/imp/dynamic"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"

	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
	ethparams "github.com/ava-labs/libevm/params"
)

// A ChainSUT is a VM's SUT, which embeds a [*SUT].
type ChainSUT interface {
	SendTx(context.Context, testing.TB, ...*types.Transaction)
	WaitForPendingTxs(context.Context, testing.TB, ...*types.Transaction)
	BuildVerify(context.Context, testing.TB, ids.ID, ...BlockOption) *blocks.Block
	BuildVerifyAccept(context.Context, testing.TB, ...BlockOption) *blocks.Block
	ParseVerifyAccept(context.Context, testing.TB, *blocks.Block) *blocks.Block
	VerifyTampered(context.Context, testing.TB, *blocks.Block, func(*types.Header)) error
	WaitForEvent(context.Context) (snowcommon.Message, error)
}

// A Chain provides the VM-specific parts of the shared ACP-226 tests.
type Chain[C any, S ChainSUT] struct {
	NewSUT                func(testing.TB, ...SUTOption[C]) (context.Context, S)
	Signer                types.Signer
	EarliestBuildTime     func(*blocks.Block) time.Time
	MinDelayExcess        func(*types.Header) *acp226.DelayExcess
	SetTimeMilliseconds   func(*types.Header, uint64)
	ErrBelowMinBlockDelay error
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

// TestVerifyRejectsBlockTimeBelowMinDelay asserts that the VM rejects a block
// built before its parent's ACP-226 minimum delay has elapsed.
func TestVerifyRejectsBlockTimeBelowMinDelay[C any, S ChainSUT](t *testing.T, chain Chain[C, S]) {
	wallet := saetest.NewUNSAFEWallet(t, 1, chain.Signer)
	ctx, sut := chain.NewSUT(t, WithMaxAllocFor[C](wallet.Addresses()...))

	sut.SendTx(ctx, t, newTransfer(t, wallet))
	parent := sut.BuildVerifyAccept(ctx, t)
	sut.SendTx(ctx, t, newTransfer(t, wallet))
	child := sut.BuildVerify(ctx, t, parent.ID())

	earlyMS := uint64(chain.EarliestBuildTime(parent).UnixMilli()) - 1 //#nosec G115 -- Known non-negative
	err := sut.VerifyTampered(ctx, t, child, func(hdr *types.Header) {
		hdr.Time = earlyMS / 1000
		chain.SetTimeMilliseconds(hdr, earlyMS)
	})
	require.ErrorIsf(t, err, chain.ErrBelowMinBlockDelay, "%T.VerifyBlock() (block below the ACP-226 minimum delay)", sut)
}

// TestWaitForEventMinDelayPacing asserts that [VM.WaitForEvent] doesn't report
// a pending tx until the preferred block's ACP-226 minimum delay has elapsed.
func TestWaitForEventMinDelayPacing[C any, S ChainSUT](t *testing.T, chain Chain[C, S]) {
	synctest.Test(t, func(t *testing.T) {
		// This test MUST NOT build or execute blocks. Doing so can trigger a
		// libevm shutdown leak that [saetest.GoleakOptions] ignores, and a
		// leaked goroutine deadlocks the synctest bubble.
		wallet := saetest.NewUNSAFEWallet(t, 1, chain.Signer)
		timeOpt, _ := WithVMTime[C](upgrade.InitiallyActiveTime)
		ctx, sut := chain.NewSUT(t, WithMaxAllocFor[C](wallet.Addresses()...), timeOpt, WithoutRPCTransport[C]())

		sut.SendTx(ctx, t, newTransfer(t, wallet))

		start := time.Now()
		got, err := sut.WaitForEvent(ctx)
		require.NoErrorf(t, err, "%T.WaitForEvent()", sut)
		require.Equalf(t, snowcommon.PendingTxs, got, "%T.WaitForEvent()", sut)
		require.Equalf(t, dynamic.InitialDelayExponent.DelayDuration(), time.Since(start), "%T.WaitForEvent() blocking duration", sut)
	})
}

// TestDynamicMinDelayExcess asserts that a built block's MinDelayExcess moves
// toward the builder's ACP-226 vote, and that a node that doesn't vote accepts
// the block.
func TestDynamicMinDelayExcess[C any, S ChainSUT](t *testing.T, chain Chain[C, S]) {
	tests := []struct {
		name    string
		desired *uint64
		want    dynamic.DelayExponent
	}{
		{
			name: "no_vote",
			want: dynamic.InitialDelayExponent,
		},
		{
			name:    "vote_up",
			desired: new(uint64(4000)), // above the 2000ms initial delay
			want:    dynamic.InitialDelayExponent.Toward(new(dynamic.DesiredDelayExponent(4000))),
		},
		{
			name:    "vote_down",
			desired: new(uint64(1000)), // below the 2000ms initial delay
			want:    dynamic.InitialDelayExponent.Toward(new(dynamic.DesiredDelayExponent(1000))),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wallet := saetest.NewUNSAFEWallet(t, 1, chain.Signer)
			timeOpt, _ := WithVMTime[C](upgrade.InitiallyActiveTime.Add(dynamic.InitialDelayExponent.DelayDuration()))
			opts := []SUTOption[C]{WithMaxAllocFor[C](wallet.Addresses()...), timeOpt}
			var (
				ctx, builder = chain.NewSUT(t, append(opts, WithMinDelayTarget[C](tt.desired))...)
				_, verifier  = chain.NewSUT(t, opts...)
			)

			builder.SendTx(ctx, t, newTransfer(t, wallet))
			builder.WaitForPendingTxs(ctx, t)
			blk := builder.BuildVerifyAccept(ctx, t)
			verifier.ParseVerifyAccept(ctx, t, blk)

			got := chain.MinDelayExcess(blk.Header())
			require.NotNilf(t, got, "%T.MinDelayExcess", blk.Header())
			assert.Equalf(t, tt.want, dynamic.DelayExponent(*got), "%T.MinDelayExcess", blk.Header())
		})
	}
}
