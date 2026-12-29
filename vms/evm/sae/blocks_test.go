// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"math/big"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/params"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
)

func TestIsAcceptedBlock(t *testing.T) {
	ctx, sut := newSUT(t, 1)

	parent := sut.lastAcceptedBlock(t)
	sibling := sut.createAndVerifyBlock(t, parent)
	// The tx makes the accepted block differ from its empty sibling.
	accepted := sut.runConsensusLoopOnPreference(t, parent, sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        &common.Address{},
		Gas:       params.TxGas,
		GasFeeCap: big.NewInt(1),
	}))
	childOfAccepted := sut.createAndVerifyBlock(t, accepted)

	tests := []struct {
		name string
		id   ids.ID
		want bool
	}{
		{name: "accepted", id: accepted.ID(), want: true},
		{name: "sibling_of_accepted", id: sibling.ID()},
		{name: "verified_child_of_accepted", id: childOfAccepted.ID()},
		{name: "unknown", id: ids.GenerateTestID()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sut.rawVM.IsAcceptedBlock(ctx, tt.id)
			require.NoError(t, err, "IsAcceptedBlock()")
			require.Equal(t, tt.want, got, "IsAcceptedBlock()")
		})
	}
}
