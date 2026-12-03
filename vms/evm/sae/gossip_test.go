// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/network/p2p/gossip"
	"github.com/ava-labs/avalanchego/vms/evm/txgossip"
)

type oneTxSet struct {
	gossip.SystemSet[txgossip.Transaction]
}

func (oneTxSet) Iterate(fn func(txgossip.Transaction) bool) {
	fn(txgossip.Transaction{})
}

func TestWithholdingSetIterate(t *testing.T) {
	tests := []struct {
		name     string
		withhold bool
	}{
		{
			name: "not_withheld",
		},
		{
			name:     "withheld",
			withhold: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := withholdingSet{oneTxSet{}, func() bool { return test.withhold }}

			var iterated bool
			s.Iterate(func(txgossip.Transaction) bool {
				iterated = true
				return true
			})
			require.Equalf(t, !test.withhold, iterated, "%T.Iterate() called fn", s)
		})
	}
}
