// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/vms/platformvm/fx"
	"github.com/ava-labs/avalanchego/vms/platformvm/platform"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
)

func newTestOwner() *secp256k1fx.OutputOwners {
	return &secp256k1fx.OutputOwners{
		Threshold: 1,
		Addrs:     []ids.ShortID{ids.GenerateTestShortID()},
	}
}

func requireNoAutoRenewedOwner(t *testing.T, c Chain, txID ids.ID, role platform.OwnerRole) {
	t.Helper()
	owner, err := c.GetAutoRenewedValidatorOwner(txID, role)
	require.ErrorIs(t, err, database.ErrNotFound)
	require.Nil(t, owner)
}

func requireAutoRenewedOwner(t *testing.T, c Chain, txID ids.ID, role platform.OwnerRole, want fx.Owner) {
	t.Helper()
	owner, err := c.GetAutoRenewedValidatorOwner(txID, role)
	require.NoError(t, err)
	require.Equal(t, want, owner)
}

// Rotated owners are stored per (staker txID, role), survive a commit and a
// reload from disk, and are removed by DeleteAutoRenewedValidatorOwners.
func TestStateAutoRenewedValidatorOwner(t *testing.T) {
	require := require.New(t)

	db := memdb.New()
	s := newTestState(t, db)

	var (
		txID      = ids.GenerateTestID()
		otherTxID = ids.GenerateTestID()
		owner1    = newTestOwner()
		owner2    = newTestOwner()
		owner3    = newTestOwner()
	)

	// Never rotated, including the cached miss.
	requireNoAutoRenewedOwner(t, s, txID, platform.ValidationRewardsOwnerRole)
	requireNoAutoRenewedOwner(t, s, txID, platform.ValidationRewardsOwnerRole)

	// In memory: the latest write for a role wins, and roles are independent.
	s.SetAutoRenewedValidatorOwner(txID, platform.ValidationRewardsOwnerRole, owner1)
	s.SetAutoRenewedValidatorOwner(txID, platform.ValidationRewardsOwnerRole, owner2)
	s.SetAutoRenewedValidatorOwner(txID, platform.ValidatorAuthorityRole, owner3)
	s.SetAutoRenewedValidatorOwner(otherTxID, platform.StakeOwnerRole, owner1)
	requireAutoRenewedOwner(t, s, txID, platform.ValidationRewardsOwnerRole, owner2)
	requireAutoRenewedOwner(t, s, txID, platform.ValidatorAuthorityRole, owner3)
	requireNoAutoRenewedOwner(t, s, txID, platform.StakeOwnerRole)
	requireNoAutoRenewedOwner(t, s, otherTxID, platform.ValidationRewardsOwnerRole)

	// The previously cached miss must not hide the committed owner.
	require.NoError(s.Commit())
	requireAutoRenewedOwner(t, s, txID, platform.ValidationRewardsOwnerRole, owner2)

	// From disk.
	require.NoError(s.Close())
	s = newTestState(t, db)
	requireAutoRenewedOwner(t, s, txID, platform.ValidationRewardsOwnerRole, owner2)
	requireAutoRenewedOwner(t, s, txID, platform.ValidatorAuthorityRole, owner3)
	requireAutoRenewedOwner(t, s, otherTxID, platform.StakeOwnerRole, owner1)
	requireNoAutoRenewedOwner(t, s, txID, platform.DelegationRewardsOwnerRole)

	// Deleting one validator's owners leaves other validators untouched.
	s.DeleteAutoRenewedValidatorOwners(txID)
	for role := range platform.NumOwnerRoles {
		requireNoAutoRenewedOwner(t, s, txID, role)
	}
	requireAutoRenewedOwner(t, s, otherTxID, platform.StakeOwnerRole, owner1)

	require.NoError(s.Commit())
	require.NoError(s.Close())
	s = newTestState(t, db)
	for role := range platform.NumOwnerRoles {
		requireNoAutoRenewedOwner(t, s, txID, role)
	}
	requireAutoRenewedOwner(t, s, otherTxID, platform.StakeOwnerRole, owner1)
}

// A diff reads through to its parent, keeps its own writes local until it is
// applied, and replays sets and deletes in order.
func TestDiffAutoRenewedValidatorOwner(t *testing.T) {
	require := require.New(t)

	s := newTestState(t, memdb.New())

	var (
		txID   = ids.GenerateTestID()
		owner1 = newTestOwner()
		owner2 = newTestOwner()
		role   = platform.ValidationRewardsOwnerRole
	)
	s.SetAutoRenewedValidatorOwner(txID, role, owner1)

	d, err := NewDiffOn(s)
	require.NoError(err)
	requireAutoRenewedOwner(t, d, txID, role, owner1)

	d.SetAutoRenewedValidatorOwner(txID, role, owner2)
	requireAutoRenewedOwner(t, d, txID, role, owner2)
	requireAutoRenewedOwner(t, s, txID, role, owner1)

	require.NoError(d.Apply(s))
	requireAutoRenewedOwner(t, s, txID, role, owner2)

	// Delete on a diff hides the parent's owner, then set again after delete.
	d, err = NewDiffOn(s)
	require.NoError(err)
	d.DeleteAutoRenewedValidatorOwners(txID)
	requireNoAutoRenewedOwner(t, d, txID, role)
	requireAutoRenewedOwner(t, s, txID, role, owner2)

	d.SetAutoRenewedValidatorOwner(txID, role, owner1)
	requireAutoRenewedOwner(t, d, txID, role, owner1)

	require.NoError(d.Apply(s))
	requireAutoRenewedOwner(t, s, txID, role, owner1)
	requireNoAutoRenewedOwner(t, s, txID, platform.StakeOwnerRole)
}
