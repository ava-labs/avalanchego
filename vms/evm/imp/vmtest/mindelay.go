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
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/vms/evm/imp/dynamic"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"

	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
	ethparams "github.com/ava-labs/libevm/params"
)

// A pacingSUT is a VM's SUT that can be sent a tx and waited on.
type pacingSUT interface {
	SendTx(context.Context, testing.TB, ...*types.Transaction)
	WaitForEvent(context.Context) (snowcommon.Message, error)
}

// TestWaitForEventMinDelayPacing asserts that [VM.WaitForEvent] doesn't report
// a pending tx until the preferred block's ACP-226 minimum delay has elapsed.
func TestWaitForEventMinDelayPacing[C any, S pacingSUT](
	t *testing.T,
	newSUT func(testing.TB, ...SUTOption[C]) (context.Context, S),
	signer types.Signer,
) {
	synctest.Test(t, func(t *testing.T) {
		// This test MUST NOT build or execute blocks. Doing so can trigger a
		// libevm shutdown leak that [saetest.GoleakOptions] ignores, and a
		// leaked goroutine deadlocks the synctest bubble.
		wallet := saetest.NewUNSAFEWallet(t, 1, signer)
		timeOpt, _ := WithVMTime[C](upgrade.InitiallyActiveTime)
		ctx, sut := newSUT(t, WithMaxAllocFor[C](wallet.Addresses()...), timeOpt, WithoutRPCTransport[C]())

		sut.SendTx(ctx, t, wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:        &common.Address{1},
			Gas:       ethparams.TxGas,
			GasFeeCap: big.NewInt(1_000 * ethparams.GWei),
			GasTipCap: big.NewInt(1),
		}))

		start := time.Now()
		got, err := sut.WaitForEvent(ctx)
		require.NoErrorf(t, err, "%T.WaitForEvent()", sut)
		require.Equalf(t, snowcommon.PendingTxs, got, "%T.WaitForEvent()", sut)
		require.Equalf(t, dynamic.InitialDelayExponent.DelayDuration(), time.Since(start), "%T.WaitForEvent() blocking duration", sut)
	})
}
