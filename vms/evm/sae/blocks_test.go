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

	parent := sut.lastAcceptedBlock(t)
	sibling := sut.createAndVerifyBlock(t, parent)
	// The tx makes the accepted block differ from its empty sibling.
	accepted := sut.runConsensusLoopOnPreference(t, parent, sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        &common.Address{},
		Gas:       params.TxGas,
		GasFeeCap: big.NewInt(1),
	}))
	childOfAccepted := sut.createAndVerifyBlock(t, accepted)

	require.NoError(t, sut.rawVM.IsAcceptedBlock(ctx, accepted.ID()), "IsAcceptedBlock(accepted)")
	require.ErrorIs(t, sut.rawVM.IsAcceptedBlock(ctx, sibling.ID()), errConflictingBlock, "IsAcceptedBlock(sibling of accepted)")
	require.ErrorIs(t, sut.rawVM.IsAcceptedBlock(ctx, childOfAccepted.ID()), database.ErrNotFound, "IsAcceptedBlock(verified child of accepted)")
	require.ErrorIs(t, sut.rawVM.IsAcceptedBlock(ctx, ids.GenerateTestID()), database.ErrNotFound, "IsAcceptedBlock(unknown)")
}
