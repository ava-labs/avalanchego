// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package executor

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/crypto/secp256k1"
	"github.com/ava-labs/avalanchego/utils/hashing"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/components/verify"
	"github.com/ava-labs/avalanchego/vms/platformvm/genesis/genesistest"
	"github.com/ava-labs/avalanchego/vms/platformvm/platform"
	"github.com/ava-labs/avalanchego/vms/platformvm/signer"
	"github.com/ava-labs/avalanchego/vms/platformvm/stakeable"
	"github.com/ava-labs/avalanchego/vms/platformvm/state"
	"github.com/ava-labs/avalanchego/vms/platformvm/status"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
	"github.com/ava-labs/avalanchego/wallet/chain/p/wallet"

	"github.com/ava-labs/avalanchego/wallet/chain/p/builder"
	walletsigner "github.com/ava-labs/avalanchego/wallet/chain/p/signer"
	"github.com/ava-labs/avalanchego/wallet/subnet/primary/common"

	"github.com/ava-labs/avalanchego/utils/crypto/bls/signer/localsigner"
)

// Key layout used by the owner rotation tests. The wallet holds keys[0:4].
// keys[4] is never in the wallet, so it plays an owner the issuer cannot sign
// for.
var (
	rotKeys              = genesistest.DefaultFundedKeys
	rotValidationKey     = rotKeys[0]
	rotDelegationKey     = rotKeys[1]
	rotAuthorityKey      = rotKeys[2]
	rotStakeKey          = rotKeys[3]
	rotOutsideWalletKey  = rotKeys[4]
	rotWalletKeys        = rotKeys[:4]
	rotAutoCompoundShare = uint32(400_000) // 60% of rewards are withdrawn each cycle
)

func ownerOf(k *secp256k1.PrivateKey) *secp256k1fx.OutputOwners {
	return &secp256k1fx.OutputOwners{Threshold: 1, Addrs: []ids.ShortID{k.Address()}}
}

func freshOwner() *secp256k1fx.OutputOwners {
	return &secp256k1fx.OutputOwners{Threshold: 1, Addrs: []ids.ShortID{ids.GenerateTestShortID()}}
}

type rotationFixture struct {
	env      *environment
	wallet   wallet.Wallet
	stakerTx *platform.Tx
	uStaker  *platform.AddAutoRenewedValidatorTx
}

// newRotationFixture adds an auto-renewed validator whose four roles are owned
// by four different keys held by the wallet.
func newRotationFixture(t *testing.T, f upgrade.Upgrade) *rotationFixture {
	require := require.New(t)

	env := newEnvironment(t, f)
	w := newWallet(t, env, walletConfig{keys: rotWalletKeys})

	sk, err := localsigner.New()
	require.NoError(err)
	pop, err := signer.NewProofOfPossession(sk)
	require.NoError(err)

	stakerTx, err := w.IssueAddAutoRenewedValidatorTx(
		ids.GenerateTestNodeID(),
		env.config.MinValidatorStake,
		pop,
		ownerOf(rotValidationKey),
		ownerOf(rotDelegationKey),
		ownerOf(rotAuthorityKey),
		reward20PercentShares,
		rotAutoCompoundShare,
		env.config.MinStakeDuration,
		common.WithChangeOwner(ownerOf(rotStakeKey)),
	)
	require.NoError(err)
	require.NoError(executeStandardTx(env, stakerTx))

	uStaker := stakerTx.Unsigned.(*platform.AddAutoRenewedValidatorTx)
	stakingInfo, err := env.state.GetStakingInfo(constants.PrimaryNetworkID, uStaker.NodeID())
	require.NoError(err)
	stakingInfo.NextPeriod = uint64(env.config.MinStakeDuration / time.Second)
	require.NoError(env.state.SetStakingInfo(constants.PrimaryNetworkID, uStaker.NodeID(), stakingInfo))
	require.NoError(env.state.Commit())

	return &rotationFixture{
		env:      env,
		wallet:   w,
		stakerTx: stakerTx,
		uStaker:  uStaker,
	}
}

const reward20PercentShares = uint32(200_000)

// executeStandardTx executes tx on top of env.state and commits it.
func executeStandardTx(env *environment, tx *platform.Tx) error {
	diff, err := state.NewDiffOn(env.state)
	if err != nil {
		return err
	}
	if _, _, _, err := StandardTx(
		&env.backend,
		state.PickFeeCalculator(env.config, env.state),
		tx,
		diff,
	); err != nil {
		return err
	}
	diff.AddTx(tx, status.Committed)
	if err := diff.Apply(env.state); err != nil {
		return err
	}
	return env.state.Commit()
}

// endCycle builds both branches of the reward proposal for the current cycle.
// When commit is true, the commit branch is applied to env.state.
func (f *rotationFixture) endCycle(t *testing.T, commit bool) (rewardTx *platform.Tx, onCommit, onAbort *state.Diff) {
	require := require.New(t)

	staker, err := f.env.state.GetCurrentValidator(constants.PrimaryNetworkID, f.uStaker.NodeID())
	require.NoError(err)

	diff, err := state.NewDiffOn(f.env.state)
	require.NoError(err)
	diff.SetTimestamp(staker.EndTime)

	rewardTx = newRewardAutoRenewedValidatorTx(t, f.stakerTx.ID(), diff.GetTimestamp())
	onCommit, err = state.NewDiffOn(diff)
	require.NoError(err)
	onAbort, err = state.NewDiffOn(diff)
	require.NoError(err)

	require.NoError(ProposalTx(
		&f.env.backend,
		state.PickFeeCalculator(f.env.config, f.env.state),
		rewardTx,
		onCommit,
		onAbort,
	))
	if commit {
		require.NoError(onCommit.Apply(f.env.state))
		require.NoError(f.env.state.Commit())
	}
	return rewardTx, onCommit, onAbort
}

func (f *rotationFixture) rotate(role platform.OwnerRole, owner *secp256k1fx.OutputOwners) (*platform.Tx, error) {
	tx, err := f.wallet.IssueSetAutoRenewedValidatorOwnerTx(f.stakerTx.ID(), role, owner)
	if err != nil {
		return nil, err
	}
	return tx, executeStandardTx(f.env, tx)
}

// resignAuth replaces the authorization credential of tx with a signature from
// key, keeping the fee credentials. This models an issuer that signs the
// authorization with a key it holds instead of the key of the owner.
func resignAuth(t *testing.T, tx *platform.Tx, key *secp256k1.PrivateKey) *platform.Tx {
	require := require.New(t)

	unsignedBytes, err := platform.Codec.Marshal(platform.CodecVersion, &tx.Unsigned)
	require.NoError(err)
	sig, err := key.SignHash(hashing.ComputeHash256(unsignedBytes))
	require.NoError(err)

	cred := &secp256k1fx.Credential{Sigs: make([][secp256k1.SignatureLen]byte, 1)}
	copy(cred.Sigs[0][:], sig)

	forged := &platform.Tx{
		Unsigned: tx.Unsigned,
		Creds:    append(append([]verify.Verifiable(nil), tx.Creds[:len(tx.Creds)-1]...), cred),
	}
	require.NoError(forged.Initialize(platform.Codec))
	return forged
}

func requireOwnedBy(t *testing.T, out verify.State, want *secp256k1fx.OutputOwners) uint64 {
	t.Helper()
	if lockOut, ok := out.(*stakeable.LockOut); ok {
		out = lockOut.TransferableOut
	}
	transferOut, ok := out.(*secp256k1fx.TransferOutput)
	require.True(t, ok, "unexpected output type %T", out)
	require.Equal(t, want.Addrs, transferOut.Addrs)
	require.Equal(t, want.Threshold, transferOut.Threshold)
	return transferOut.Amt
}

// Rewards withdrawn after a rotation go to the new owner, on both the commit
// and the abort branch.
func TestOwnerRotationRewardsGoToNewOwner(t *testing.T) {
	require := require.New(t)
	f := newRotationFixture(t, upgrade.Latest)

	// First cycle, before any rotation: paid to the creation-time owner.
	rewardTx, _, _ := f.endCycle(t, true)
	utxos, err := f.env.state.GetRewardUTXOs(rewardTx.ID())
	require.NoError(err)
	require.NotEmpty(utxos)
	requireOwnedBy(t, utxos[0].Out, ownerOf(rotValidationKey))

	newOwner := freshOwner()
	_, err = f.rotate(platform.ValidationRewardsOwnerRole, newOwner)
	require.NoError(err)

	// Second cycle: paid to the rotated owner.
	rewardTx, _, onAbort := f.endCycle(t, true)
	utxos, err = f.env.state.GetRewardUTXOs(rewardTx.ID())
	require.NoError(err)
	require.NotEmpty(utxos)
	requireOwnedBy(t, utxos[0].Out, newOwner)

	// Abort branch of the same cycle returns the principal to the unchanged
	// stake owner and pays accrued rewards to the rotated owner.
	// The first cycle restaked part of its reward, so the abort branch pays
	// accrued validation rewards at output index 0 of the reward tx.
	abortReward, err := onAbort.GetUTXO((&avax.UTXOID{TxID: rewardTx.ID(), OutputIndex: 0}).InputID())
	require.NoError(err)
	requireOwnedBy(t, abortReward.Out, newOwner)
	stakeUTXO, err := onAbort.GetUTXO((&avax.UTXOID{
		TxID:        f.stakerTx.ID(),
		OutputIndex: uint32(len(f.uStaker.Outputs())),
	}).InputID())
	require.NoError(err)
	requireOwnedBy(t, stakeUTXO.Out, ownerOf(rotStakeKey))

	// The validator leaves the set on abort, so its rotated owners are
	// removed there. On commit it renews and keeps them.
	_, err = onAbort.GetAutoRenewedValidatorOwner(f.stakerTx.ID(), platform.ValidationRewardsOwnerRole)
	require.ErrorIs(err, database.ErrNotFound)
	owner, err := f.env.state.GetAutoRenewedValidatorOwner(f.stakerTx.ID(), platform.ValidationRewardsOwnerRole)
	require.NoError(err)
	require.Equal(newOwner, owner)

	// Third cycle: the rotation survives the renewal.
	rewardTx, _, _ = f.endCycle(t, true)
	utxos, err = f.env.state.GetRewardUTXOs(rewardTx.ID())
	require.NoError(err)
	require.NotEmpty(utxos)
	requireOwnedBy(t, utxos[0].Out, newOwner)
}

// An owner can be rotated many times. Each rotation must be signed by the
// owner in effect at that time, and the old owner loses control.
func TestOwnerRotationChained(t *testing.T) {
	require := require.New(t)
	f := newRotationFixture(t, upgrade.Latest)

	// validationKey -> delegationKey (held by the wallet) -> fresh.
	_, err := f.rotate(platform.ValidationRewardsOwnerRole, ownerOf(rotDelegationKey))
	require.NoError(err)

	final := freshOwner()
	secondTx, err := f.rotate(platform.ValidationRewardsOwnerRole, final)
	require.NoError(err)

	// The second rotation was authorized by delegationKey, not by the
	// original owner.
	forged := resignAuth(t, secondTx, rotValidationKey)
	require.NotEqual(secondTx.ID(), forged.ID())

	rewardTx, _, _ := f.endCycle(t, true)
	utxos, err := f.env.state.GetRewardUTXOs(rewardTx.ID())
	require.NoError(err)
	require.NotEmpty(utxos)
	requireOwnedBy(t, utxos[0].Out, final)

	// The wallet does not hold the current owner, so it refuses to build the
	// rotation.
	_, err = f.wallet.Builder().NewSetAutoRenewedValidatorOwnerTx(f.stakerTx.ID(), platform.ValidationRewardsOwnerRole, ownerOf(rotValidationKey))
	require.ErrorIs(err, builder.ErrInsufficientAuthorization)

	// The original owner can no longer rotate. Build a tx for a role the
	// wallet can fund, retarget it, and sign the authorization with the
	// original owner's key.
	utx, err := f.wallet.Builder().NewSetAutoRenewedValidatorOwnerTx(f.stakerTx.ID(), platform.DelegationRewardsOwnerRole, ownerOf(rotValidationKey))
	require.NoError(err)
	utx.Role = platform.ValidationRewardsOwnerRole
	tx, err := walletSignAll(t, f, utx)
	require.NoError(err)
	err = executeStandardTx(f.env, resignAuth(t, tx, rotValidationKey))
	require.ErrorIs(err, errUnauthorizedModification)
}

// The validator authority and the fee payer cannot redirect funds: rotating a
// fund-receiving owner needs that owner's own signature.
func TestOwnerRotationRequiresCurrentOwner(t *testing.T) {
	for _, role := range []platform.OwnerRole{
		platform.ValidationRewardsOwnerRole,
		platform.DelegationRewardsOwnerRole,
		platform.StakeOwnerRole,
	} {
		t.Run(role.String(), func(t *testing.T) {
			require := require.New(t)
			f := newRotationFixture(t, upgrade.Latest)

			utx, err := f.wallet.Builder().NewSetAutoRenewedValidatorOwnerTx(f.stakerTx.ID(), role, freshOwner())
			require.NoError(err)
			tx, err := walletSignAll(t, f, utx)
			require.NoError(err)

			// Signed with the validator authority key instead of the owner.
			err = executeStandardTx(f.env, resignAuth(t, tx, rotAuthorityKey))
			require.ErrorIs(err, errUnauthorizedModification)

			// Signed with a key that holds nothing to do with the validator.
			err = executeStandardTx(f.env, resignAuth(t, tx, rotOutsideWalletKey))
			require.ErrorIs(err, errUnauthorizedModification)

			// The correctly signed tx is accepted.
			require.NoError(executeStandardTx(f.env, tx))
		})
	}
}

// After rotating the stake owner, the principal is returned to the new owner
// with the original amounts, on both branches of the final cycle.
func TestOwnerRotationStakeReturnedToNewOwner(t *testing.T) {
	require := require.New(t)
	f := newRotationFixture(t, upgrade.Latest)

	newOwner := freshOwner()
	_, err := f.rotate(platform.StakeOwnerRole, newOwner)
	require.NoError(err)

	// Request a graceful exit, signed by the validator authority.
	exitTx, err := f.wallet.IssueSetAutoRenewedValidatorConfigTx(f.stakerTx.ID(), rotAutoCompoundShare, 0)
	require.NoError(err)
	require.NoError(executeStandardTx(f.env, exitTx))

	_, onCommit, onAbort := f.endCycle(t, false)
	for name, diff := range map[string]*state.Diff{"commit": onCommit, "abort": onAbort} {
		var returned uint64
		for i, stakeOut := range f.uStaker.StakeOuts {
			utxo, err := diff.GetUTXO((&avax.UTXOID{
				TxID:        f.stakerTx.ID(),
				OutputIndex: uint32(len(f.uStaker.Outputs()) + i),
			}).InputID())
			require.NoError(err, name)
			amount := requireOwnedBy(t, utxo.Out, newOwner)
			require.Equal(stakeOut.Out.Amount(), amount, name)
			returned += amount
		}
		require.Equal(f.uStaker.Weight(), returned, name)
	}

	_, err = onCommit.GetCurrentValidator(constants.PrimaryNetworkID, f.uStaker.NodeID())
	require.ErrorIs(err, database.ErrNotFound)

	// The validator has exited on both branches, so its rotated owners are
	// removed.
	for name, diff := range map[string]*state.Diff{"commit": onCommit, "abort": onAbort} {
		_, err := diff.GetAutoRenewedValidatorOwner(f.stakerTx.ID(), platform.StakeOwnerRole)
		require.ErrorIs(err, database.ErrNotFound, name)
	}
}

// Stakeable lock times are kept when the stake owner is rotated.
func TestWithStakeOwnerKeepsLocktime(t *testing.T) {
	require := require.New(t)
	newOwner := freshOwner()

	locked := &stakeable.LockOut{
		Locktime: 12345,
		TransferableOut: &secp256k1fx.TransferOutput{
			Amt:          7,
			OutputOwners: *ownerOf(rotStakeKey),
		},
	}
	out, err := platform.WithStakeOwner(locked, newOwner)
	require.NoError(err)
	lockOut, ok := out.(*stakeable.LockOut)
	require.True(ok)
	require.Equal(uint64(12345), lockOut.Locktime)
	require.Equal(uint64(7), requireOwnedBy(t, out, newOwner))
}

// Rotating the validator authority moves control of the config tx to the new
// authority.
func TestOwnerRotationValidatorAuthority(t *testing.T) {
	require := require.New(t)
	f := newRotationFixture(t, upgrade.Latest)

	// authorityKey -> stakeKey (also held by the wallet).
	_, err := f.rotate(platform.ValidatorAuthorityRole, ownerOf(rotStakeKey))
	require.NoError(err)

	// The wallet now signs the config tx with the new authority.
	configTx, err := f.wallet.IssueSetAutoRenewedValidatorConfigTx(f.stakerTx.ID(), 1_000_000, f.env.config.MinStakeDuration)
	require.NoError(err)

	// The old authority is rejected.
	err = executeStandardTx(f.env, resignAuth(t, configTx, rotAuthorityKey))
	require.ErrorIs(err, errUnauthorizedModification)

	require.NoError(executeStandardTx(f.env, configTx))
	stakingInfo, err := f.env.state.GetStakingInfo(constants.PrimaryNetworkID, f.uStaker.NodeID())
	require.NoError(err)
	require.Equal(uint32(1_000_000), stakingInfo.AutoCompoundRewardShares)
}

// The tx is rejected before the Igloo upgrade.
func TestOwnerRotationBeforeActivation(t *testing.T) {
	require := require.New(t)
	f := newRotationFixture(t, upgrade.Helicon)

	_, err := f.rotate(platform.ValidationRewardsOwnerRole, freshOwner())
	require.ErrorIs(err, errIglooUpgradeNotActive)
}

// Rotation is only possible while the validator is running, and only for the
// latest validator tx of a node.
func TestOwnerRotationAfterExit(t *testing.T) {
	require := require.New(t)
	f := newRotationFixture(t, upgrade.Latest)

	exitTx, err := f.wallet.IssueSetAutoRenewedValidatorConfigTx(f.stakerTx.ID(), rotAutoCompoundShare, 0)
	require.NoError(err)
	require.NoError(executeStandardTx(f.env, exitTx))
	f.endCycle(t, true)

	_, err = f.rotate(platform.ValidationRewardsOwnerRole, freshOwner())
	require.ErrorIs(err, database.ErrNotFound)
}

// walletSignAll signs utx with the fixture wallet. Missing auth signatures are
// left empty and are replaced by resignAuth.
func walletSignAll(t *testing.T, f *rotationFixture, utx platform.UnsignedTx) (*platform.Tx, error) {
	t.Helper()
	return walletsigner.SignUnsigned(context.Background(), f.wallet.Signer(), utx)
}
