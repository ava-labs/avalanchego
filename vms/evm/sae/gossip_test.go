// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"math/big"
	"testing"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/params"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/p2p/gossip"
	"github.com/ava-labs/avalanchego/utils"
	"github.com/ava-labs/avalanchego/vms/evm/txgossip"
)

type oneTxSet struct {
	gossip.SystemSet[txgossip.Transaction]
}

func (oneTxSet) Iterate(fn func(txgossip.Transaction) bool) {
	fn(txgossip.Transaction{})
}

func TestWithholdingSetIterate(t *testing.T) {
	now := time.Unix(100, 0)
	tests := []struct {
		name     string
		until    time.Time
		withheld bool
	}{
		{
			name: "not_proposer",
		},
		{
			name:     "inside_window",
			until:    now.Add(time.Nanosecond),
			withheld: true,
		},
		{
			name:  "window_end",
			until: now,
		},
		{
			name:  "after_window",
			until: now.Add(-time.Nanosecond),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			until := new(utils.Atomic[time.Time])
			until.Set(test.until)
			s := withholdingSet{oneTxSet{}, until, func() time.Time { return now }}

			var iterated bool
			s.Iterate(func(txgossip.Transaction) bool {
				iterated = true
				return true
			})
			require.Equalf(t, !test.withheld, iterated, "%T.Iterate() called fn", s)
		})
	}
}

func TestPullGossipWithheldWhileExpectedProposer(t *testing.T) {
	n := newNetworkedSUTs(t, 2, 0)
	proposer, peer := n.validators[0], n.validators[1]

	proposer.rawVM.SetExpectedProposerUntil(time.Now().Add(time.Hour))

	tx := proposer.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        &common.Address{},
		Gas:       params.TxGas,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(1),
		Value:     big.NewInt(1),
	})
	// Unlike [txgossip.Set.SendTx], Add doesn't push-gossip the transaction so
	// the peer can only pull it.
	require.NoErrorf(t, proposer.rawVM.mempool.Add(txgossip.Transaction{Transaction: tx}), "%T.Add()", proposer.rawVM.mempool)

	pulled := func() bool {
		return peer.rawVM.mempool.Has(ids.ID(tx.Hash()))
	}
	const tick = 100 * time.Millisecond
	require.Neverf(t, pulled, 3*time.Second, tick, "tx %x pulled from expected proposer", tx.Hash())

	proposer.rawVM.SetExpectedProposerUntil(time.Time{})
	// Each second the peer pulls from one validator, sampled from both itself
	// and the proposer.
	require.Eventuallyf(t, pulled, 30*time.Second, tick, "tx %x not pulled after the proposer window", tx.Hash())
}
