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

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/ids"
)

func TestIsAcceptedBlock(t *testing.T) {
	ctx, sut := newSUT(t, 1)

	newTx := func() *types.Transaction {
		return sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:        &common.Address{},
			Gas:       params.TxGas,
			GasFeeCap: big.NewInt(1),
		})
	}
	parent := sut.lastAcceptedBlock(t)
	sibling := sut.createAndVerifyBlock(t, parent, newTx())
	accepted := sut.runConsensusLoopOnPreference(t, parent, newTx())
	require.Equal(t, sibling.Height(), accepted.Height(), "sibling and accepted heights")
	require.NotEqual(t, sibling.ID(), accepted.ID(), "sibling and accepted IDs")
	acceptedChild := sut.createAndVerifyBlock(t, accepted, newTx())

	require.NoError(t, sut.rawVM.IsAcceptedBlock(ctx, accepted.ID()), "IsAcceptedBlock(accepted)")
	require.ErrorIs(t, sut.rawVM.IsAcceptedBlock(ctx, sibling.ID()), errConflictingBlock, "IsAcceptedBlock(sibling of accepted)")
	require.ErrorIs(t, sut.rawVM.IsAcceptedBlock(ctx, acceptedChild.ID()), database.ErrNotFound, "IsAcceptedBlock(verified child of accepted)")
	require.ErrorIs(t, sut.rawVM.IsAcceptedBlock(ctx, ids.GenerateTestID()), database.ErrNotFound, "IsAcceptedBlock(unknown)")
}
