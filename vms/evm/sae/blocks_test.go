// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"math/big"
	"testing"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/params"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"

	saeparams "github.com/ava-labs/avalanchego/vms/evm/params"
)

func TestIsAcceptedBlock(t *testing.T) {
	opt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	ctx, sut := newSUT(t, 1, opt)

	settled := sut.runConsensusLoop(t)
	vmTime.AdvanceToSettle(ctx, t, settled)
	for range 2 {
		vmTime.AdvanceToSettle(ctx, t, sut.runConsensusLoop(t))
	}
	_, ok := sut.rawVM.consensusCritical.Load(settled.Hash())
	require.Falsef(t, ok, "%T[%#x] still in VM memory", settled, settled.Hash())

	parent := sut.lastAcceptedBlock(t)
	sibling := sut.createAndVerifyBlock(t, parent)
	// The tx makes the accepted block differ from its empty sibling.
	accepted := sut.runConsensusLoopOnPreference(t, parent, sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        &common.Address{},
		Gas:       params.TxGas,
		GasFeeCap: big.NewInt(1),
	}))
	childOfAccepted := sut.createAndVerifyBlock(t, accepted)

	// Pre-SAE VMs persisted blocks before acceptance and marked preferred
	// blocks as canonical.
	legacyUnaccepted := types.NewBlockWithHeader(&types.Header{Number: accepted.Number()})
	rawdb.WriteBlock(sut.db, legacyUnaccepted)
	legacyPreferred := types.NewBlockWithHeader(&types.Header{Number: new(big.Int).SetUint64(childOfAccepted.Height())})
	rawdb.WriteBlock(sut.db, legacyPreferred)
	rawdb.WriteCanonicalHash(sut.db, legacyPreferred.Hash(), legacyPreferred.NumberU64())

	tests := []struct {
		name string
		id   ids.ID
		want bool
	}{
		{name: "accepted", id: accepted.ID(), want: true},
		{name: "settled_and_not_in_memory", id: settled.ID(), want: true},
		{name: "sibling_of_accepted", id: sibling.ID()},
		{name: "verified_child_of_accepted", id: childOfAccepted.ID()},
		{name: "unknown", id: ids.GenerateTestID()},
		{name: "legacy_unaccepted_on_disk", id: ids.ID(legacyUnaccepted.Hash())},
		{name: "legacy_preferred_above_last_accepted", id: ids.ID(legacyPreferred.Hash())},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sut.rawVM.IsAcceptedBlock(ctx, tt.id)
			require.NoError(t, err, "IsAcceptedBlock()")
			require.Equal(t, tt.want, got, "IsAcceptedBlock()")
		})
	}
}
