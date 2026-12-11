// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package executor

import (
	"errors"
	"fmt"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/platformvm/fx"
	"github.com/ava-labs/avalanchego/vms/platformvm/platform"
	"github.com/ava-labs/avalanchego/vms/platformvm/state"
	"github.com/ava-labs/avalanchego/vms/platformvm/txs/fee"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
)

var errIglooUpgradeNotActive = errors.New("attempting to use an Igloo-upgrade feature prior to activation")

// autoRenewedOwner returns the owner of [role] currently in effect for the
// auto-renewed validator created by [stakerTx] with ID [txID]: the owner set by
// the latest SetAutoRenewedValidatorOwnerTx, or the owner from [stakerTx] if
// the role was never rotated.
func autoRenewedOwner(
	chainState state.Chain,
	stakerTx *platform.AddAutoRenewedValidatorTx,
	txID ids.ID,
	role platform.OwnerRole,
) (fx.Owner, error) {
	if !role.Valid() {
		return nil, platform.ErrInvalidOwnerRole
	}
	owner, err := chainState.GetAutoRenewedValidatorOwner(txID, role)
	switch {
	case err == nil:
		return owner, nil
	case errors.Is(err, database.ErrNotFound):
		return stakerTx.CreationOwner(role)
	default:
		return nil, fmt.Errorf("getting %s owner: %w", role, err)
	}
}

// autoRenewedOwners holds the owners that receive funds from an auto-renewed
// validator at the end of a cycle.
type autoRenewedOwners struct {
	validationRewards fx.Owner
	delegationRewards fx.Owner
	// stake is nil if the stake owner was never rotated, in which case the
	// stake outputs of the creation tx are returned unchanged.
	stake *secp256k1fx.OutputOwners
}

func getAutoRenewedOwners(
	chainState state.Chain,
	stakerTx *platform.AddAutoRenewedValidatorTx,
	txID ids.ID,
) (autoRenewedOwners, error) {
	validationRewards, err := autoRenewedOwner(chainState, stakerTx, txID, platform.ValidationRewardsOwnerRole)
	if err != nil {
		return autoRenewedOwners{}, err
	}
	delegationRewards, err := autoRenewedOwner(chainState, stakerTx, txID, platform.DelegationRewardsOwnerRole)
	if err != nil {
		return autoRenewedOwners{}, err
	}
	owners := autoRenewedOwners{
		validationRewards: validationRewards,
		delegationRewards: delegationRewards,
	}

	stakeOwnerIntf, err := chainState.GetAutoRenewedValidatorOwner(txID, platform.StakeOwnerRole)
	switch {
	case errors.Is(err, database.ErrNotFound):
		return owners, nil
	case err != nil:
		return autoRenewedOwners{}, fmt.Errorf("getting %s owner: %w", platform.StakeOwnerRole, err)
	}
	stakeOwner, ok := stakeOwnerIntf.(*secp256k1fx.OutputOwners)
	if !ok {
		return autoRenewedOwners{}, fmt.Errorf("%w: %T", platform.ErrUnsupportedStakeOwner, stakeOwnerIntf)
	}
	owners.stake = stakeOwner
	return owners, nil
}

// unstakeAutoRenewedUTXOs returns the principal of an auto-renewed validator to
// [stakeOwner], or to the stake outputs of the creation tx if [stakeOwner] is
// nil.
func unstakeAutoRenewedUTXOs(
	stakerTx *platform.AddAutoRenewedValidatorTx,
	txID ids.ID,
	stakeOwner *secp256k1fx.OutputOwners,
	chainState *state.Diff,
) error {
	if stakeOwner == nil {
		unstakeUTXOs(stakerTx, txID, chainState)
		return nil
	}

	outputIndexOffset := len(stakerTx.Outputs())
	for i, out := range stakerTx.Stake() {
		newOut, err := platform.WithStakeOwner(out.Output(), stakeOwner)
		if err != nil {
			return err
		}
		chainState.AddUTXO(&avax.UTXO{
			UTXOID: avax.UTXOID{
				TxID:        txID,
				OutputIndex: uint32(outputIndexOffset + i),
			},
			Asset: out.Asset,
			Out:   newOut,
		})
	}
	return nil
}

// verifySetAutoRenewedValidatorOwnerTx verifies that [tx] can be executed on
// [chainState].
func verifySetAutoRenewedValidatorOwnerTx(
	backend *Backend,
	feeCalculator fee.Calculator,
	chainState state.Chain,
	sTx *platform.Tx,
	tx *platform.SetAutoRenewedValidatorOwnerTx,
) error {
	if !backend.Config.UpgradeConfig.IsIglooActivated(chainState.GetTimestamp()) {
		return errIglooUpgradeNotActive
	}

	if err := sTx.SyntacticVerify(backend.Ctx); err != nil {
		return err
	}

	if err := avax.VerifyMemoFieldLength(tx.Memo, true /*=isDurangoActive*/); err != nil {
		return err
	}

	stakerTx, _, err := chainState.GetTx(tx.TxID)
	if err != nil {
		return fmt.Errorf("getting staker tx: %w", err)
	}

	autoRenewedStakerTx, ok := stakerTx.Unsigned.(*platform.AddAutoRenewedValidatorTx)
	if !ok {
		return fmt.Errorf("%w: %T", errInvalidStakerTxType, stakerTx.Unsigned)
	}

	validator, err := chainState.GetCurrentValidator(constants.PrimaryNetworkID, autoRenewedStakerTx.NodeID())
	if err != nil {
		return fmt.Errorf("getting validator %s from state: %w", autoRenewedStakerTx.NodeID(), err)
	}

	if tx.TxID != validator.TxID {
		return fmt.Errorf("%w: wrong tx id", errInvalidStakerTx)
	}

	if !backend.Bootstrapped.Get() {
		// Not bootstrapped yet -- don't need to do full verification.
		return nil
	}

	if tx.Role == platform.StakeOwnerRole {
		// The principal is returned as secp256k1fx outputs, so the new stake
		// owner must be a secp256k1fx owner.
		if _, ok := tx.Owner.(*secp256k1fx.OutputOwners); !ok {
			return fmt.Errorf("%w: %T", platform.ErrUnsupportedStakeOwner, tx.Owner)
		}
	}

	// The current owner of the role must authorize the change. This keeps the
	// property that the validator authority cannot redirect funds.
	currentOwner, err := autoRenewedOwner(chainState, autoRenewedStakerTx, tx.TxID, tx.Role)
	if err != nil {
		return err
	}

	baseTxCreds, err := verifyAuthorization(backend.Fx, sTx, currentOwner, tx.Auth)
	if err != nil {
		return err
	}

	if err := verifySpend(
		backend,
		feeCalculator,
		chainState,
		tx,
		baseTxCreds,
	); err != nil {
		return err
	}

	return nil
}

// SetAutoRenewedValidatorOwnerTx replaces one owner of an auto-renewed
// validator. The change takes effect immediately.
func (e *standardTxExecutor) SetAutoRenewedValidatorOwnerTx(tx *platform.SetAutoRenewedValidatorOwnerTx) error {
	if err := verifySetAutoRenewedValidatorOwnerTx(e.backend, e.feeCalculator, e.state, e.tx, tx); err != nil {
		return err
	}

	e.state.SetAutoRenewedValidatorOwner(tx.TxID, tx.Role, tx.Owner)

	avax.Consume(e.state, tx.Ins)
	avax.Produce(e.state, e.tx.ID(), tx.Outs)

	return nil
}
