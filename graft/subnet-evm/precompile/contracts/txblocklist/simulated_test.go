// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package txblocklist_test

import (
	"crypto/ecdsa"
	"math/big"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/crypto"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/subnet-evm/core"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/params"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/params/extras"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/plugin/evm/customtypes"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/plugin/evm/vmerrors"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/allowlist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/deployerallowlist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txallowlist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txblocklist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txblocklist/txblocklisttest/bindings"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/utilstest"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/precompileconfig"

	sim "github.com/ava-labs/avalanchego/graft/subnet-evm/ethclient/simulated"
	ethparams "github.com/ava-labs/libevm/params"
)

func TestMain(m *testing.M) {
	core.RegisterExtras()
	customtypes.Register()
	params.RegisterExtras()
	m.Run()
}

type sut struct {
	*sim.Backend
	blockList *bindings.ITxBlockList
	admin     *ecdsa.PrivateKey
	user      *ecdsa.PrivateKey
}

// newSUT returns a chain with the tx block list, where admin is an admin and
// user has no role. The configs of any other precompiles are built from the
// address of user.
func newSUT(t *testing.T, others ...func(user common.Address) precompileconfig.Config) *sut {
	t.Helper()
	newKey := func() (*ecdsa.PrivateKey, common.Address) {
		key, err := crypto.GenerateKey()
		require.NoError(t, err, "crypto.GenerateKey()")
		return key, crypto.PubkeyToAddress(key.PublicKey)
	}
	admin, adminAddress := newKey()
	user, userAddress := newKey()

	precompiles := extras.Precompiles{
		txblocklist.ConfigKey: txblocklist.NewConfig(new(uint64(0)), []common.Address{adminAddress}, nil, nil),
	}
	for _, other := range others {
		config := other(userAddress)
		precompiles[config.Key()] = config
	}
	chainConfig := params.Copy(params.TestChainConfig)
	params.GetExtra(&chainConfig).GenesisPrecompiles = precompiles

	funded := types.Account{Balance: big.NewInt(ethparams.Ether)}
	backend := sim.NewBackend(
		types.GenesisAlloc{adminAddress: funded, userAddress: funded},
		sim.WithChainConfig(&chainConfig),
	)
	t.Cleanup(func() {
		require.NoErrorf(t, backend.Close(), "%T.Close()", backend)
	})

	blockList, err := bindings.NewITxBlockList(txblocklist.ContractAddress, backend.Client())
	require.NoError(t, err, "bindings.NewITxBlockList()")
	return &sut{
		Backend:   backend,
		blockList: blockList,
		admin:     admin,
		user:      user,
	}
}

// send signs a transaction and returns the error of its submission.
func (s *sut) send(t *testing.T, from *ecdsa.PrivateKey, to *common.Address, data []byte) (*types.Transaction, error) {
	t.Helper()
	client := s.Client()
	nonce, err := client.NonceAt(t.Context(), crypto.PubkeyToAddress(from.PublicKey), nil)
	require.NoErrorf(t, err, "%T.NonceAt()", client)
	config := params.TestChainConfig
	tx, err := types.SignNewTx(from, types.LatestSigner(config), &types.DynamicFeeTx{
		ChainID:   config.ChainID,
		Nonce:     nonce,
		GasFeeCap: big.NewInt(100 * ethparams.GWei),
		GasTipCap: big.NewInt(ethparams.GWei),
		Gas:       100_000,
		To:        to,
		Data:      data,
	})
	require.NoError(t, err, "types.SignNewTx()")
	return tx, client.SendTransaction(t.Context(), tx)
}

func (s *sut) requireAccepted(t *testing.T, from *ecdsa.PrivateKey, to *common.Address, data []byte) {
	t.Helper()
	tx, err := s.send(t, from, to, data)
	require.NoError(t, err, "SendTransaction()")
	utilstest.WaitReceiptSuccessful(t, s.Backend, tx)
}

func (s *sut) requireRejected(t *testing.T, from *ecdsa.PrivateKey, to *common.Address, data []byte, want error) {
	t.Helper()
	_, err := s.send(t, from, to, data)
	require.ErrorContains(t, err, want.Error()) //nolint:forbidigo // RPC error
}

func (s *sut) set(t *testing.T, name string, account common.Address) {
	t.Helper()
	s.requireAccepted(t, s.admin, &txblocklist.ContractAddress, pack(t, name, account))
}

func TestBlockedSender(t *testing.T) {
	var (
		s        = newSUT(t)
		user     = crypto.PubkeyToAddress(s.user.PublicKey)
		transfer = &common.Address{0xff}
		call     = &txblocklist.ContractAddress
		callData = pack(t, "readBlockList", user)
		// This init code deploys a contract with no code.
		initCode = []byte{0x00}
	)

	s.requireAccepted(t, s.user, transfer, nil)
	s.requireAccepted(t, s.user, call, callData)
	s.requireAccepted(t, s.user, nil, initCode)

	s.set(t, "setBlocked", user)
	role, err := s.blockList.ReadBlockList(nil, user)
	require.NoErrorf(t, err, "%T.ReadBlockList()", s.blockList)
	require.Equal(t, txblocklist.BlockedRole.Big(), role)

	s.requireRejected(t, s.user, transfer, nil, vmerrors.ErrSenderAddressBlocked)
	s.requireRejected(t, s.user, call, callData, vmerrors.ErrSenderAddressBlocked)
	s.requireRejected(t, s.user, nil, initCode, vmerrors.ErrSenderAddressBlocked)
	s.requireAccepted(t, s.admin, &user, nil) // a blocked address can receive

	s.set(t, "setNone", user)
	s.requireAccepted(t, s.user, transfer, nil)
	s.requireAccepted(t, s.user, call, callData)
	s.requireAccepted(t, s.user, nil, initCode)
}

// TestBlockedSender_AllowLists verifies that a block applies to an address that
// the tx allow list and the deployer allow list both permit, and that an
// address without a role on the tx allow list stays rejected.
func TestBlockedSender_AllowLists(t *testing.T) {
	s := newSUT(t,
		func(user common.Address) precompileconfig.Config {
			return txallowlist.NewConfig(new(uint64(0)), []common.Address{user}, nil, nil)
		},
		func(user common.Address) precompileconfig.Config {
			return deployerallowlist.NewConfig(new(uint64(0)), []common.Address{user}, nil, nil)
		},
	)
	user := crypto.PubkeyToAddress(s.user.PublicKey)
	admin := crypto.PubkeyToAddress(s.admin.PublicKey)

	setBlocked := pack(t, "setBlocked", user)
	s.requireRejected(t, s.admin, &txblocklist.ContractAddress, setBlocked, vmerrors.ErrSenderAddressNotAllowListed)

	setEnabled, err := allowlist.PackModifyAllowList(admin, allowlist.EnabledRole)
	require.NoError(t, err, "allowlist.PackModifyAllowList()")
	s.requireAccepted(t, s.user, &txallowlist.ContractAddress, setEnabled)

	s.requireAccepted(t, s.admin, &txblocklist.ContractAddress, setBlocked)
	s.requireRejected(t, s.user, &common.Address{0xff}, nil, vmerrors.ErrSenderAddressBlocked)
	s.requireRejected(t, s.user, nil, []byte{0x00}, vmerrors.ErrSenderAddressBlocked)
}
