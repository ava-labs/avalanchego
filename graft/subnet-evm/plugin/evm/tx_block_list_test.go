// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package evm

import (
	"crypto/ecdsa"
	"encoding/json"
	"math/big"
	"testing"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/evm/utils"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/core"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/params/extras"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/plugin/evm/extension"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/plugin/evm/vmerrors"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txblocklist"
	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/vms/components/chain"
)

// TestTxBlockListUpgrade activates and disables the tx block list on a chain
// that did not have it at genesis. While it is active, an address is blocked
// after its transaction entered the mempool. That transaction must not prevent
// blocks from being built.
func TestTxBlockListUpgrade(t *testing.T) {
	var (
		enableTime  = upgrade.InitiallyActiveTime.Add(time.Hour)
		disableTime = enableTime.Add(time.Hour)
		admin, user = testEthAddrs[0], testEthAddrs[1]
	)
	upgradeJSON, err := json.Marshal(&extras.UpgradeConfig{
		PrecompileUpgrades: []extras.PrecompileUpgrade{
			{Config: txblocklist.NewConfig(utils.TimeToNewUint64(enableTime), []common.Address{admin}, nil, nil)},
			{Config: txblocklist.NewDisableConfig(utils.TimeToNewUint64(disableTime))},
		},
	})
	require.NoError(t, err, "json.Marshal()")

	vm := newVM(t, testVMConfig{
		genesisJSON: genesisJSONSubnetEVM,
		upgradeJSON: string(upgradeJSON),
	}).vm
	defer func() {
		require.NoErrorf(t, vm.Shutdown(t.Context()), "%T.Shutdown()", vm)
	}()

	poolHeads := make(chan core.NewTxPoolReorgEvent, 1)
	sub := vm.txPool.SubscribeNewReorgEvent(poolHeads)
	defer sub.Unsubscribe()

	adminKey, userKey := testKeys[0].ToECDSA(), testKeys[1].ToECDSA()
	newTx := func(key *ecdsa.PrivateKey, nonce uint64, tip int64, to common.Address, data []byte) *types.Transaction {
		tx, err := types.SignNewTx(key, types.LatestSigner(vm.chainConfig), &types.DynamicFeeTx{
			ChainID:   vm.chainConfig.ChainID,
			Nonce:     nonce,
			GasFeeCap: big.NewInt(10 * testMinGasPrice),
			GasTipCap: big.NewInt(tip),
			Gas:       100_000,
			To:        &to,
			Data:      data,
		})
		require.NoError(t, err, "types.SignNewTx()")
		return tx
	}
	issue := func(tx *types.Transaction) error {
		return vm.txPool.AddRemotesSync([]*types.Transaction{tx})[0]
	}
	// requireNextBlock accepts one block at now, and requires its transactions
	// and the role of user after it.
	requireNextBlock := func(now time.Time, wantRole txblocklist.Role, wantTxs ...*types.Transaction) {
		t.Helper()
		vm.clock.Set(now)
		blk := issueAndAccept(t, vm)
		<-poolHeads

		ethBlock := blk.(*chain.BlockWrapper).Block.(extension.ExtendedBlock).GetEthBlock()
		got := make([]common.Hash, 0, len(ethBlock.Transactions()))
		for _, tx := range ethBlock.Transactions() {
			got = append(got, tx.Hash())
		}
		want := make([]common.Hash, 0, len(wantTxs))
		for _, tx := range wantTxs {
			want = append(want, tx.Hash())
		}
		require.Equal(t, want, got, "block transactions")

		state, err := vm.blockChain.StateAt(ethBlock.Root())
		require.NoErrorf(t, err, "%T.StateAt()", vm.blockChain)
		require.Equal(t, wantRole, txblocklist.GetRole(state, user), "role of user")
	}

	// Before activation, a call to the address of the precompile has no effect.
	setBlocked, err := txblocklist.ABI.Pack("setBlocked", user)
	require.NoError(t, err, "ABI.Pack()")
	early := newTx(adminKey, 0, 1, txblocklist.ContractAddress, setBlocked)
	require.NoError(t, issue(early), "issue(early)")
	requireNextBlock(enableTime.Add(-time.Minute), txblocklist.NoRole, early)

	activate := newTx(adminKey, 1, 1, admin, nil)
	require.NoError(t, issue(activate), "issue(activate)")
	requireNextBlock(enableTime, txblocklist.NoRole, activate)

	// The higher tip orders block before pending.
	pending := newTx(userKey, 0, 1, admin, nil)
	require.NoError(t, issue(pending), "issue(pending)")
	block := newTx(adminKey, 2, 2, txblocklist.ContractAddress, setBlocked)
	require.NoError(t, issue(block), "issue(block)")
	requireNextBlock(enableTime.Add(time.Minute), txblocklist.BlockedRole, block)

	require.ErrorIs(t, issue(newTx(userKey, 1, 1, admin, nil)), vmerrors.ErrSenderAddressBlocked)
	require.True(t, vm.txPool.Has(pending.Hash()), "pending transaction stays in the mempool")

	other := newTx(adminKey, 3, 1, admin, nil)
	require.NoError(t, issue(other), "issue(other)")
	requireNextBlock(enableTime.Add(2*time.Minute), txblocklist.BlockedRole, other)

	// Upgrades apply before transactions, so the first block after the disable
	// time can include the pending transaction.
	requireNextBlock(disableTime, txblocklist.NoRole, pending)
}
