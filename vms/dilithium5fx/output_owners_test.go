// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package dilithium5fx

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
)

func TestMintOutputOwnersVerifyNil(t *testing.T) {
	out := (*OutputOwners)(nil)
	if err := out.Verify(); err == nil {
		t.Fatalf("OutputOwners.Verify should have returned an error due to an nil output")
	}
}

func TestMintOutputOwnersExactEquals(t *testing.T) {
	out0 := (*OutputOwners)(nil)
	out1 := (*OutputOwners)(nil)
	if !out0.Equals(out1) {
		t.Fatalf("Outputs should have equaled")
	}
}

func TestMintOutputOwnersNotEqual(t *testing.T) {
	out0 := &OutputOwners{
		Threshold: 1,
		Addrs: []ids.ShortID{
			ids.ShortEmpty,
		},
	}
	out1 := &OutputOwners{
		Threshold: 1,
		Addrs: []ids.ShortID{
			{1},
		},
	}
	if out0.Equals(out1) {
		t.Fatalf("Outputs should not have equaled")
	}
}

func TestMintOutputOwnersNotSorted(t *testing.T) {
	out := &OutputOwners{
		Threshold: 1,
		Addrs: []ids.ShortID{
			{1},
			{0},
		},
	}
	if err := out.Verify(); err == nil {
		t.Fatalf("Verification should have failed due to unsorted addresses")
	}
	out.Sort()
	if err := out.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestMarshalJSONRequiresCtxWhenAddrsArePresent(t *testing.T) {
	out := &OutputOwners{
		Threshold: 1,
		Addrs: []ids.ShortID{
			{1},
			{0},
		},
	}

	_, err := out.MarshalJSON()
	require.ErrorIs(t, err, errMarshal)
}

func TestMarshalJSONDoesNotRequireCtxWhenAddrsAreAbsent(t *testing.T) {
	out := &OutputOwners{
		Threshold: 1,
		Locktime:  2,
		Addrs:     []ids.ShortID{},
	}

	b, err := out.MarshalJSON()
	require.NoError(t, err)

	jsonData := string(b)
	require.JSONEq(t, `{"addresses":[],"locktime":2,"threshold":1}`, jsonData)
}
