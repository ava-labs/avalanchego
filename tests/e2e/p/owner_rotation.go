// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package p

import (
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/api/admin"
	"github.com/ava-labs/avalanchego/api/info"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/tests/fixture/e2e"
	"github.com/ava-labs/avalanchego/tests/fixture/tmpnet"
	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/utils/crypto/secp256k1"
	"github.com/ava-labs/avalanchego/utils/units"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/platformvm"
	"github.com/ava-labs/avalanchego/vms/platformvm/platform"
	"github.com/ava-labs/avalanchego/vms/platformvm/reward"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
	"github.com/ava-labs/avalanchego/wallet/subnet/primary"
	"github.com/ava-labs/avalanchego/wallet/subnet/primary/common"

	pwallet "github.com/ava-labs/avalanchego/wallet/chain/p/wallet"
)

// This test asserts global P-Chain supply values so it cannot run concurrently with
// other supply-changing tests.
var _ = e2e.DescribePChain("[Auto-Renewed Validators] [Owner Rotation]", ginkgo.Serial, func() {
	tc := e2e.NewTestContext()

	ginkgo.It("should rotate the owners of a running auto-renewed validator", func() {
		const (
			validatorWeight          = 2_000 * units.Avax
			delegationShares         = uint32(reward.PercentDenominator * 0.10) // 10%
			autoCompoundRewardShares = uint32(reward.PercentDenominator * 0.40) // 40%
			// The first cycle must be long enough to issue both rotations and
			// the config checks before it ends.
			firstPeriod  = 45 * time.Second
			secondPeriod = 15 * time.Second

			gasAmount = 10 * units.Avax
		)

		env := e2e.GetEnv(tc)
		infoClient := info.NewClient(env.GetRandomNodeURI().URI)
		requireIglooActivated(tc, infoClient)

		tc.By("adding an ephemeral node")
		node := e2e.AddEphemeralNode(tc, env.GetNetwork(), tmpnet.NewEphemeralNode(tmpnet.FlagsMap{}))
		e2e.WaitForHealthy(tc, node)

		walletNodeURI := env.GetRandomNodeURI()
		pvmClient := platformvm.NewClient(walletNodeURI.URI)
		upgrades, err := infoClient.Upgrades(tc.DefaultContext())
		require.NoError(tc, err)
		rewardsCalculator := reward.NewPrimaryNetworkCalculator(
			GetRewardConfig(tc, admin.NewClient(walletNodeURI.URI)),
			*upgrades,
		)

		var (
			// fundingKey pays for the stake and all tx fees and receives all change.
			fundingKey = e2e.NewPrivateKey(tc)

			validationRewardKey = e2e.NewPrivateKey(tc)
			delegationRewardKey = e2e.NewPrivateKey(tc)
			authorityKey        = e2e.NewPrivateKey(tc)
			stakeKey            = e2e.NewPrivateKey(tc)

			newValidationRewardKey = e2e.NewPrivateKey(tc)
			newAuthorityKey        = e2e.NewPrivateKey(tc)
			newStakeKey            = e2e.NewPrivateKey(tc)

			fundingOwner = ownerOf(fundingKey)
		)

		tc.By("funding the validator and old authority keys", func() {
			fundingWallet := e2e.NewWallet(tc, env.NewKeychain(), walletNodeURI).P()
			fundKeyFrom(tc, fundingWallet, fundingKey, validatorWeight+gasAmount)
			// The old authority holds its own UTXOs so that a stale wallet can
			// pay for a config tx without touching the funding key's UTXOs.
			fundKeyFrom(tc, fundingWallet, authorityKey, units.Avax)
		})

		// (1) Create the validator with distinct keys for every role.
		var (
			validatorTxID   ids.ID
			supplyAfterAdd  uint64
			firstPotential  uint64
			firstStartTime  time.Time
			stakeKeyBalance uint64
		)
		tc.By("adding the node as an auto-renewed validator with distinct owners", func() {
			supplyBefore := currentSupply(tc, pvmClient)

			nodeID, nodePOP, err := info.NewClient(node.GetAccessibleURI()).GetNodeID(tc.DefaultContext())
			require.NoError(tc, err)

			wallet := e2e.NewWallet(tc, secp256k1fx.NewKeychain(fundingKey), walletNodeURI).P()
			tx, err := wallet.IssueAddAutoRenewedValidatorTx(
				nodeID,
				validatorWeight,
				nodePOP,
				ownerOf(validationRewardKey),
				ownerOf(delegationRewardKey),
				ownerOf(authorityKey),
				delegationShares,
				autoCompoundRewardShares,
				firstPeriod,
				// Unlocked stake outputs use the change owner, so this makes
				// stakeKey the stake owner. Change also goes to stakeKey.
				common.WithChangeOwner(ownerOf(stakeKey)),
				tc.WithDefaultContext(),
			)
			require.NoError(tc, err)
			validatorTxID = tx.ID()

			addTx, ok := tx.Unsigned.(*platform.AddAutoRenewedValidatorTx)
			require.True(tc, ok)
			stakeOwner, err := platform.StakeOwner(addTx.StakeOuts)
			require.NoError(tc, err)
			require.Equal(tc, []ids.ShortID{stakeKey.Address()}, stakeOwner.Addrs)

			validator := currentValidator(tc, pvmClient, node.NodeID)
			require.Equal(tc, validatorTxID, validator.TxID)
			firstStartTime = time.Unix(int64(validator.StartTime), 0)
			firstPotential = rewardsCalculator.Calculate(firstStartTime, firstPeriod, validatorWeight, supplyBefore)
			supplyAfterAdd = currentSupply(tc, pvmClient)
			require.Equal(tc, supplyBefore+firstPotential, supplyAfterAdd)
		})

		tc.By("checking the API reports the creation owners", func() {
			validator := currentValidator(tc, pvmClient, node.NodeID)
			require.Equal(tc, clientOwnerOf(validationRewardKey), validator.ValidationRewardOwner)
			require.Equal(tc, clientOwnerOf(delegationRewardKey), validator.DelegationRewardOwner)
			require.NotNil(tc, validator.AutoRenewedConfig)
			require.Equal(tc, clientOwnerOf(authorityKey), validator.AutoRenewedConfig.ValidatorAuthority)
			require.Nil(tc, validator.AutoRenewedConfig.StakeOwner)
		})

		// A wallet created before the rotation caches the old authority. It is
		// used below to check that the chain itself rejects the old authority.
		var staleAuthorityWallet pwallet.Wallet
		tc.By("creating a wallet for the old authority before rotating", func() {
			staleAuthorityWallet = e2e.NewWalletWithConfig(
				tc,
				secp256k1fx.NewKeychain(authorityKey),
				walletNodeURI,
				primary.WalletConfig{AutoRenewedValidatorTxIDs: []ids.ID{validatorTxID}},
			).P()
		})

		// (2) Rotate the validation rewards owner and the validator authority.
		tc.By("rotating the validation rewards owner and the validator authority", func() {
			wallet := e2e.NewWalletWithConfig(
				tc,
				secp256k1fx.NewKeychain(fundingKey, validationRewardKey, authorityKey),
				walletNodeURI,
				primary.WalletConfig{AutoRenewedValidatorTxIDs: []ids.ID{validatorTxID}},
			).P()

			_, err := wallet.IssueSetAutoRenewedValidatorOwnerTx(
				validatorTxID,
				platform.ValidationRewardsOwnerRole,
				ownerOf(newValidationRewardKey),
				common.WithChangeOwner(fundingOwner),
				tc.WithDefaultContext(),
			)
			require.NoError(tc, err)

			_, err = wallet.IssueSetAutoRenewedValidatorOwnerTx(
				validatorTxID,
				platform.ValidatorAuthorityRole,
				ownerOf(newAuthorityKey),
				common.WithChangeOwner(fundingOwner),
				tc.WithDefaultContext(),
			)
			require.NoError(tc, err)
		})

		// (3) The API reports the owners in effect.
		tc.By("checking getCurrentValidators reports the rotated owners", func() {
			validator := currentValidator(tc, pvmClient, node.NodeID)
			require.Equal(tc, validatorTxID, validator.TxID)
			require.Equal(tc, clientOwnerOf(newValidationRewardKey), validator.ValidationRewardOwner)
			require.Equal(tc, clientOwnerOf(delegationRewardKey), validator.DelegationRewardOwner)
			require.Equal(tc, clientOwnerOf(newAuthorityKey), validator.AutoRenewedConfig.ValidatorAuthority)
			require.Nil(tc, validator.AutoRenewedConfig.StakeOwner)
			// Rotation does not change any other validator state.
			require.Equal(tc, validatorWeight, validator.Weight)
			require.Equal(tc, uint64(firstStartTime.Unix()), validator.StartTime)
			require.Equal(tc, uint64(firstPeriod.Seconds()), validator.AutoRenewedConfig.NextPeriod)
		})

		// (4) A wallet built from scratch resolves the owners in effect.
		tc.By("checking a fresh wallet cannot authorize with the old authority", func() {
			wallet := e2e.NewWalletWithConfig(
				tc,
				secp256k1fx.NewKeychain(fundingKey, authorityKey),
				walletNodeURI,
				primary.WalletConfig{AutoRenewedValidatorTxIDs: []ids.ID{validatorTxID}},
			).P()
			_, err := wallet.Builder().NewSetAutoRenewedValidatorConfigTx(
				validatorTxID,
				autoCompoundRewardShares,
				secondPeriod,
				common.WithChangeOwner(fundingOwner),
			)
			require.ErrorContains(tc, err, "insufficient authorization")
			tc.Log().Info("fresh wallet with old authority rejected as expected", zap.Error(err))
		})

		tc.By("checking the chain rejects a config tx signed by the old authority", func() {
			_, err := staleAuthorityWallet.IssueSetAutoRenewedValidatorConfigTx(
				validatorTxID,
				autoCompoundRewardShares,
				0,
				common.WithChangeOwner(ownerOf(authorityKey)),
				tc.WithDefaultContext(),
			)
			require.ErrorContains(tc, err, "unauthorized modification")
			tc.Log().Info("stale wallet with old authority rejected by the chain as expected", zap.Error(err))
			require.Equal(tc, uint64(firstPeriod.Seconds()), currentValidator(tc, pvmClient, node.NodeID).AutoRenewedConfig.NextPeriod)
		})

		tc.By("setting the next period with a fresh wallet holding the new authority", func() {
			wallet := e2e.NewWalletWithConfig(
				tc,
				secp256k1fx.NewKeychain(fundingKey, newAuthorityKey),
				walletNodeURI,
				primary.WalletConfig{AutoRenewedValidatorTxIDs: []ids.ID{validatorTxID}},
			).P()
			_, err := wallet.IssueSetAutoRenewedValidatorConfigTx(
				validatorTxID,
				autoCompoundRewardShares,
				secondPeriod,
				common.WithChangeOwner(fundingOwner),
				tc.WithDefaultContext(),
			)
			require.NoError(tc, err)
			require.Equal(tc, uint64(secondPeriod.Seconds()), currentValidator(tc, pvmClient, node.NodeID).AutoRenewedConfig.NextPeriod)
		})

		// (5) The first cycle's withdrawn rewards go to the new owner.
		tc.By("waiting for the first staking cycle to complete", func() {
			waitForAutoRenewedCycleEnd(tc, pvmClient, node.NodeID)
		})

		var (
			restaked1, withdrawn1 uint64
			secondPotential       uint64
		)
		tc.By("checking the first cycle's rewards were paid to the rotated owner", func() {
			restaked1, withdrawn1 = reward.Split(firstPotential, autoCompoundRewardShares)
			require.NotZero(tc, withdrawn1)
			require.Equal(tc, withdrawn1, balanceOf(tc, walletNodeURI, newValidationRewardKey))
			require.Zero(tc, balanceOf(tc, walletNodeURI, validationRewardKey))
			require.Zero(tc, balanceOf(tc, walletNodeURI, delegationRewardKey))

			validator := currentValidator(tc, pvmClient, node.NodeID)
			require.Equal(tc, validatorWeight+restaked1, validator.Weight)
			require.Equal(tc, uint64(secondPeriod.Seconds()), validator.EndTime-validator.StartTime)
			// Rotated owners survive the renewal.
			require.Equal(tc, clientOwnerOf(newValidationRewardKey), validator.ValidationRewardOwner)
			require.Equal(tc, clientOwnerOf(newAuthorityKey), validator.AutoRenewedConfig.ValidatorAuthority)

			secondPotential = rewardsCalculator.Calculate(
				time.Unix(int64(validator.StartTime), 0),
				secondPeriod,
				validatorWeight+restaked1,
				supplyAfterAdd,
			)
			require.Equal(tc, supplyAfterAdd+secondPotential, currentSupply(tc, pvmClient))
		})

		// (6) Rotate the stake owner, exit, and check the stake is returned to it.
		tc.By("rotating the stake owner", func() {
			wallet := e2e.NewWalletWithConfig(
				tc,
				secp256k1fx.NewKeychain(fundingKey, stakeKey),
				walletNodeURI,
				primary.WalletConfig{AutoRenewedValidatorTxIDs: []ids.ID{validatorTxID}},
			).P()
			_, err := wallet.IssueSetAutoRenewedValidatorOwnerTx(
				validatorTxID,
				platform.StakeOwnerRole,
				ownerOf(newStakeKey),
				common.WithChangeOwner(fundingOwner),
				tc.WithDefaultContext(),
			)
			require.NoError(tc, err)
			require.Equal(tc, clientOwnerOf(newStakeKey), currentValidator(tc, pvmClient, node.NodeID).AutoRenewedConfig.StakeOwner)
		})

		tc.By("requesting a graceful exit with the new authority", func() {
			wallet := e2e.NewWalletWithConfig(
				tc,
				secp256k1fx.NewKeychain(fundingKey, newAuthorityKey),
				walletNodeURI,
				primary.WalletConfig{AutoRenewedValidatorTxIDs: []ids.ID{validatorTxID}},
			).P()
			_, err := wallet.IssueSetAutoRenewedValidatorConfigTx(
				validatorTxID,
				autoCompoundRewardShares,
				0,
				common.WithChangeOwner(fundingOwner),
				tc.WithDefaultContext(),
			)
			require.NoError(tc, err)
			stakeKeyBalance = balanceOf(tc, walletNodeURI, stakeKey)
		})

		tc.By("waiting for the validator to exit", func() {
			requireValidatorRemoved(tc, pvmClient, node.NodeID, "validator should have exited after period=0")
		})

		tc.By("checking the stake was returned to the rotated stake owner", func() {
			require.Equal(tc, validatorWeight, balanceOf(tc, walletNodeURI, newStakeKey))
			require.Equal(tc, stakeKeyBalance, balanceOf(tc, walletNodeURI, stakeKey))
		})

		tc.By("checking all validation rewards were paid to the rotated owner", func() {
			require.Equal(tc, withdrawn1+restaked1+secondPotential, balanceOf(tc, walletNodeURI, newValidationRewardKey))
			require.Zero(tc, balanceOf(tc, walletNodeURI, validationRewardKey))
			require.Zero(tc, balanceOf(tc, walletNodeURI, delegationRewardKey))
			require.Equal(tc, supplyAfterAdd+secondPotential, currentSupply(tc, pvmClient))
		})

		tc.By("stopping node to free up resources for a bootstrap check", func() {
			require.NoError(tc, node.Stop(tc.DefaultContext()))
		})
	})
})

func requireIglooActivated(tc *e2e.GinkgoTestContext, infoClient *info.Client) {
	upgrades, err := infoClient.Upgrades(tc.DefaultContext())
	require.NoError(tc, err)

	if upgrades.IglooTime.Equal(upgrade.UnscheduledActivationTime) {
		ginkgo.Skip("skipping test because Igloo isn't scheduled")
	}

	if wait := time.Until(upgrades.IglooTime); wait > 0 {
		tc.By("waiting for Igloo activation", func() {
			time.Sleep(wait)
		})
	}

	tc.Eventually(func() bool {
		upgrades, err = infoClient.Upgrades(tc.DefaultContext())
		require.NoError(tc, err)

		return upgrades.IsIglooActivated(time.Now())
	}, e2e.DefaultTimeout, e2e.DefaultPollingInterval, "Igloo should have activated")
}

func ownerOf(key *secp256k1.PrivateKey) *secp256k1fx.OutputOwners {
	return &secp256k1fx.OutputOwners{
		Threshold: 1,
		Addrs:     []ids.ShortID{key.Address()},
	}
}

func clientOwnerOf(key *secp256k1.PrivateKey) *platformvm.ClientOwner {
	return &platformvm.ClientOwner{
		Locktime:  0,
		Threshold: 1,
		Addresses: []ids.ShortID{key.Address()},
	}
}

func fundKeyFrom(tc *e2e.GinkgoTestContext, wallet pwallet.Wallet, key *secp256k1.PrivateKey, amount uint64) {
	_, err := wallet.IssueBaseTx(
		[]*avax.TransferableOutput{{
			Asset: avax.Asset{ID: wallet.Builder().Context().AVAXAssetID},
			Out: &secp256k1fx.TransferOutput{
				Amt:          amount,
				OutputOwners: *ownerOf(key),
			},
		}},
		tc.WithDefaultContext(),
	)
	require.NoError(tc, err)
}
