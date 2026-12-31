// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package platform

import (
	"errors"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/vms/components/verify"
	"github.com/ava-labs/avalanchego/vms/platformvm/fx"
)

var (
	_ UnsignedTx = (*SetAutoRenewedValidatorOwnerTx)(nil)

	ErrInvalidOwnerRole = errors.New("invalid owner role")
	errMissingOwner     = errors.New("missing owner")
)

// OwnerRole identifies which owner of an auto-renewed validator is rotated by a
// [SetAutoRenewedValidatorOwnerTx].
type OwnerRole uint8

const (
	// ValidationRewardsOwnerRole is the owner of withdrawn validation rewards.
	ValidationRewardsOwnerRole OwnerRole = iota
	// DelegationRewardsOwnerRole is the owner of withdrawn delegatee rewards.
	DelegationRewardsOwnerRole
	// StakeOwnerRole is the owner of the principal returned on exit.
	StakeOwnerRole
	// ValidatorAuthorityRole is the owner allowed to modify the validator.
	ValidatorAuthorityRole

	// NumOwnerRoles is the number of rotatable owners. Per-role state is
	// sized by this constant, so adding a role cannot index out of range.
	NumOwnerRoles
)

func (r OwnerRole) Valid() bool {
	return r < NumOwnerRoles
}

func (r OwnerRole) String() string {
	switch r {
	case ValidationRewardsOwnerRole:
		return "validationRewardsOwner"
	case DelegationRewardsOwnerRole:
		return "delegationRewardsOwner"
	case StakeOwnerRole:
		return "stakeOwner"
	case ValidatorAuthorityRole:
		return "validatorAuthority"
	default:
		return "unknown"
	}
}

// SetAutoRenewedValidatorOwnerTx replaces one owner of an auto-renewed
// validator. It must be authorized by the current owner of that role, so it
// does not give [AddAutoRenewedValidatorTx.ValidatorAuthority] any new power
// over funds.
type SetAutoRenewedValidatorOwnerTx struct {
	// Metadata, inputs and outputs
	BaseTx `serialize:"true"`

	// ID of the tx that created the auto-renewed validator.
	TxID ids.ID `serialize:"true" json:"txID"`

	// Which owner is replaced.
	Role OwnerRole `serialize:"true" json:"role"`

	// Proves that the issuer controls the current owner of [Role].
	Auth verify.Verifiable `serialize:"true" json:"auth"`

	// The new owner of [Role]. Takes effect immediately.
	Owner fx.Owner `serialize:"true" json:"owner"`
}

func (tx *SetAutoRenewedValidatorOwnerTx) InitCtx(ctx *snow.Context) {
	tx.BaseTx.InitCtx(ctx)
	tx.Owner.InitCtx(ctx)
}

func (tx *SetAutoRenewedValidatorOwnerTx) SyntacticVerify(ctx *snow.Context) error {
	switch {
	case tx == nil:
		return ErrNilTx
	case tx.SyntacticallyVerified:
		// already passed syntactic verification
		return nil
	case tx.TxID == ids.Empty:
		return errMissingTxID
	case !tx.Role.Valid():
		return ErrInvalidOwnerRole
	case tx.Owner == nil:
		return errMissingOwner
	}

	if err := tx.BaseTx.SyntacticVerify(ctx); err != nil {
		return err
	}

	if err := verify.All(tx.Auth, tx.Owner); err != nil {
		return err
	}

	tx.SyntacticallyVerified = true
	return nil
}

func (tx *SetAutoRenewedValidatorOwnerTx) Visit(visitor TxVisitor) error {
	return visitor.SetAutoRenewedValidatorOwnerTx(tx)
}
