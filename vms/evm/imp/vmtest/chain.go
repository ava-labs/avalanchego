// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package vmtest

import (
	"context"
	"testing"
	"time"

	"github.com/ava-labs/libevm/core/types"

	"github.com/ava-labs/avalanchego/graft/evm/acp226"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/evmclient"

	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
)

// A ChainSUT is a VM's SUT, which embeds a [*SUT].
type ChainSUT interface {
	EthClient() *evmclient.Client
	SendTx(context.Context, testing.TB, ...*types.Transaction)
	WaitForPendingTxs(context.Context, testing.TB, ...*types.Transaction)
	BuildVerify(context.Context, testing.TB, ids.ID, ...BlockOption) *blocks.Block
	BuildVerifyAccept(context.Context, testing.TB, ...BlockOption) *blocks.Block
	ParseVerifyAccept(context.Context, testing.TB, *blocks.Block) *blocks.Block
	VerifyTampered(context.Context, testing.TB, *blocks.Block, func(*types.Header)) error
	WaitForEvent(context.Context) (snowcommon.Message, error)
}

// A Chain provides the VM-specific parts of the shared tests.
type Chain struct {
	NewSUT                func(testing.TB, ...SUTOption) (context.Context, ChainSUT)
	Signer                types.Signer
	EarliestBuildTime     func(*blocks.Block) time.Time
	MinDelayExcess        func(*types.Header) *acp226.DelayExcess
	SetTimeMilliseconds   func(*types.Header, uint64)
	ErrBelowMinBlockDelay error
}

// RunTests runs the tests shared by every VM.
func RunTests(t *testing.T, chain Chain) {
	for name, test := range map[string]func(*testing.T, Chain){
		"ConfigResolvePendingToLastExecuted":  testConfigResolvePendingToLastExecuted,
		"VerifyRejectsBlockTimeBelowMinDelay": testVerifyRejectsBlockTimeBelowMinDelay,
		"WaitForEventMinDelayPacing":          testWaitForEventMinDelayPacing,
		"DynamicMinDelayExcess":               testDynamicMinDelayExcess,
	} {
		t.Run(name, func(t *testing.T) { test(t, chain) })
	}
}
