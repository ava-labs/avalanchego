// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package platform

import (
	"errors"
	"fmt"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/platformvm/fx"
	"github.com/ava-labs/avalanchego/vms/platformvm/stakeable"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
)

var (
	ErrMixedStakeOwners      = errors.New("stake outputs have different owners")
	ErrUnsupportedStakeOwner = errors.New("unsupported stake output owner")
)

// AutoRenewedOwnerID returns the ID that wallets use to track the current
// owner of [role] for the auto-renewed validator created by [txID].
//
// The validator authority keeps using [txID] itself, which is how wallets
// already track it.
func AutoRenewedOwnerID(txID ids.ID, role OwnerRole) ids.ID {
	if role == ValidatorAuthorityRole {
		return txID
	}
	return txID.Prefix(uint64(role) + 1)
}

// CreationOwner returns the owner of [role] as set in [tx].
func (tx *AddAutoRenewedValidatorTx) CreationOwner(role OwnerRole) (fx.Owner, error) {
	switch role {
	case ValidationRewardsOwnerRole:
		return tx.ValidatorRewardsOwner, nil
	case DelegationRewardsOwnerRole:
		return tx.DelegatorRewardsOwner, nil
	case StakeOwnerRole:
		return StakeOwner(tx.StakeOuts)
	case ValidatorAuthorityRole:
		return tx.ValidatorAuthority, nil
	default:
		return nil, ErrInvalidOwnerRole
	}
}

// StakeOwner returns the owner shared by all [stakeOuts]. Stake owner rotation
// is only defined when every stake output has the same owner.
func StakeOwner(stakeOuts []*avax.TransferableOutput) (*secp256k1fx.OutputOwners, error) {
	var owner *secp256k1fx.OutputOwners
	for _, out := range stakeOuts {
		transferOut, _, err := splitStakeOutput(out.Out)
		if err != nil {
			return nil, err
		}
		switch {
		case owner == nil:
			owner = &transferOut.OutputOwners
		case !owner.Equals(&transferOut.OutputOwners):
			return nil, ErrMixedStakeOwners
		}
	}
	if owner == nil {
		return nil, ErrUnsupportedStakeOwner
	}
	return owner, nil
}

// WithStakeOwner returns a copy of [out] that is owned by [owner]. The amount
// and any stakeable locktime are kept.
func WithStakeOwner(out avax.TransferableOut, owner *secp256k1fx.OutputOwners) (avax.TransferableOut, error) {
	transferOut, locktime, err := splitStakeOutput(out)
	if err != nil {
		return nil, err
	}
	newOut := &secp256k1fx.TransferOutput{
		Amt:          transferOut.Amt,
		OutputOwners: *owner,
	}
	if locktime == 0 {
		return newOut, nil
	}
	return &stakeable.LockOut{
		Locktime:        locktime,
		TransferableOut: newOut,
	}, nil
}

func splitStakeOutput(out avax.TransferableOut) (*secp256k1fx.TransferOutput, uint64, error) {
	var locktime uint64
	if lockOut, ok := out.(*stakeable.LockOut); ok {
		locktime = lockOut.Locktime
		out = lockOut.TransferableOut
	}
	transferOut, ok := out.(*secp256k1fx.TransferOutput)
	if !ok {
		return nil, 0, fmt.Errorf("%w: %T", ErrUnsupportedStakeOwner, out)
	}
	return transferOut, locktime, nil
}
