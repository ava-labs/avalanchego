// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package common

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/set"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
)

func TestMatchOwners(t *testing.T) {
	var (
		addr0 = ids.GenerateTestShortID()
		addr1 = ids.GenerateTestShortID()
		addr2 = ids.GenerateTestShortID()
		addr3 = ids.GenerateTestShortID()
	)

	tests := []struct {
		name            string
		owners          *secp256k1fx.OutputOwners
		addrs           set.Set[ids.ShortID]
		minIssuanceTime uint64
		wantSigs        []uint32
		wantOK          bool
	}{
		{
			name: "match",
			owners: &secp256k1fx.OutputOwners{
				Threshold: 2,
				Addrs:     []ids.ShortID{addr0, addr1, addr2},
			},
			addrs:    set.Of(addr0, addr2),
			wantSigs: []uint32{0, 2},
			wantOK:   true,
		},
		{
			name: "more_matches_than_threshold",
			owners: &secp256k1fx.OutputOwners{
				Threshold: 2,
				Addrs:     []ids.ShortID{addr0, addr1, addr2, addr3},
			},
			addrs:    set.Of(addr0, addr2, addr3),
			wantSigs: []uint32{0, 2},
			wantOK:   true,
		},
		{
			name: "not_enough_addresses",
			owners: &secp256k1fx.OutputOwners{
				Threshold: 2,
				Addrs:     []ids.ShortID{addr0, addr1},
			},
			addrs:    set.Of(addr0),
			wantSigs: []uint32{0},
			wantOK:   false,
		},
		{
			name: "locked",
			owners: &secp256k1fx.OutputOwners{
				Locktime:  2,
				Threshold: 1,
				Addrs:     []ids.ShortID{addr0},
			},
			addrs:           set.Of(addr0),
			minIssuanceTime: 1,
			wantSigs:        nil,
			wantOK:          false,
		},
		{
			name:     "zero_threshold",
			owners:   &secp256k1fx.OutputOwners{},
			addrs:    set.Of(addr0),
			wantSigs: []uint32{},
			wantOK:   true,
		},
		{
			name: "threshold_exceeds_addresses",
			owners: &secp256k1fx.OutputOwners{
				Threshold: 2,
				Addrs:     []ids.ShortID{addr0},
			},
			addrs:    set.Of(addr0),
			wantSigs: []uint32{0},
			wantOK:   false,
		},
		{
			name: "max_threshold",
			owners: &secp256k1fx.OutputOwners{
				Threshold: math.MaxUint32,
				Addrs:     []ids.ShortID{addr0},
			},
			addrs:    set.Of(addr0),
			wantSigs: []uint32{0},
			wantOK:   false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require := require.New(t)

			gotSigs, gotOK := MatchOwners(test.owners, test.addrs, test.minIssuanceTime)
			require.Equal(test.wantSigs, gotSigs)
			require.Equal(test.wantOK, gotOK)
		})
	}
}
