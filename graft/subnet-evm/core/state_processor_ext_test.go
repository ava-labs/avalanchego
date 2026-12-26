// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package core

import (
	"crypto/ecdsa"
	"math/big"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/crypto"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/evm/utils"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/consensus/dummy"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/params"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/params/extras"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/plugin/evm/vmerrors"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txallowlist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txblocklist"

	ethparams "github.com/ava-labs/libevm/params"
)

// TestBadTxAllowListBlock tests the output generated when the
// blockchain imports a bad block with a transaction from a
// non-whitelisted TX Allow List address.
func TestBadTxAllowListBlock(t *testing.T) {
	var (
		db       = rawdb.NewMemoryDatabase()
		testAddr = common.HexToAddress("0x71562b71999873DB5b286dF957af199Ec94617F7")

		config = params.WithExtra(
			&params.ChainConfig{
				ChainID:             big.NewInt(1),
				HomesteadBlock:      big.NewInt(0),
				EIP150Block:         big.NewInt(0),
				EIP155Block:         big.NewInt(0),
				EIP158Block:         big.NewInt(0),
				ByzantiumBlock:      big.NewInt(0),
				ConstantinopleBlock: big.NewInt(0),
				PetersburgBlock:     big.NewInt(0),
				IstanbulBlock:       big.NewInt(0),
				MuirGlacierBlock:    big.NewInt(0),
				BerlinBlock:         big.NewInt(0),
				LondonBlock:         big.NewInt(0),
			},
			&extras.ChainConfig{
				FeeConfig: params.DefaultFeeConfig,
				NetworkUpgrades: extras.NetworkUpgrades{
					SubnetEVMTimestamp: utils.PointerTo[uint64](0),
				},
				GenesisPrecompiles: extras.Precompiles{
					txallowlist.ConfigKey: txallowlist.NewConfig(utils.PointerTo[uint64](0), nil, nil, nil),
				},
			},
		)
		signer     = types.LatestSigner(config)
		testKey, _ = crypto.HexToECDSA("b71c71a67e1177ad4e901695e1b4b9ee17ae16c6668d313eac2f96dbcda3f291")

		gspec = &Genesis{
			Config: config,
			Alloc: types.GenesisAlloc{
				testAddr: types.Account{
					Balance: big.NewInt(1000000000000000000), // 1 ether
					Nonce:   0,
				},
			},
			GasLimit: params.GetExtra(config).FeeConfig.GasLimit.Uint64(),
		}
		blockchain, _ = NewBlockChain(db, DefaultCacheConfig, gspec, dummy.NewCoinbaseFaker(), vm.Config{}, common.Hash{}, false)
	)
	defer blockchain.Stop()

	mkDynamicTx := func(nonce uint64, to common.Address, gasLimit uint64, gasTipCap, gasFeeCap *big.Int) *types.Transaction {
		tx, _ := types.SignTx(types.NewTx(&types.DynamicFeeTx{
			Nonce:     nonce,
			GasTipCap: gasTipCap,
			GasFeeCap: gasFeeCap,
			Gas:       gasLimit,
			To:        &to,
			Value:     big.NewInt(0),
		}), signer, testKey)
		return tx
	}

	defer blockchain.Stop()
	for i, tt := range []struct {
		txs  []*types.Transaction
		want error
	}{
		{ // Nonwhitelisted address
			txs: []*types.Transaction{
				mkDynamicTx(0, common.Address{}, ethparams.TxGas, big.NewInt(0), big.NewInt(225000000000)),
			},
			want: vmerrors.ErrSenderAddressNotAllowListed,
		},
	} {
		block := GenerateBadBlock(gspec.ToBlock(), dummy.NewCoinbaseFaker(), tt.txs, gspec.Config)
		_, err := blockchain.InsertChain(types.Blocks{block})
		require.ErrorIs(t, err, tt.want, "test %d", i)
	}
}

// TestInsertChain_BlockedSender tests that a block is invalid if it has a
// transaction from a blocked address. The second case blocks the address in the
// same block, before its transaction.
func TestInsertChain_BlockedSender(t *testing.T) {
	adminKey, err := crypto.GenerateKey()
	require.NoError(t, err, "crypto.GenerateKey()")
	userKey, err := crypto.GenerateKey()
	require.NoError(t, err, "crypto.GenerateKey()")
	var (
		admin = crypto.PubkeyToAddress(adminKey.PublicKey)
		user  = crypto.PubkeyToAddress(userKey.PublicKey)
	)
	setBlocked, err := txblocklist.ABI.Pack("setBlocked", user)
	require.NoError(t, err, "ABI.Pack()")

	newTx := func(key *ecdsa.PrivateKey, to common.Address, data []byte) *types.Transaction {
		tx, err := types.SignNewTx(key, types.LatestSigner(params.TestChainConfig), &types.DynamicFeeTx{
			ChainID:   params.TestChainConfig.ChainID,
			GasFeeCap: big.NewInt(225 * ethparams.GWei),
			GasTipCap: big.NewInt(0),
			Gas:       100_000,
			To:        &to,
			Data:      data,
		})
		require.NoError(t, err, "types.SignNewTx()")
		return tx
	}
	userTx := newTx(userKey, common.Address{}, nil)

	tests := []struct {
		name    string
		blocked []common.Address
		txs     []*types.Transaction
	}{
		{
			name:    "blocked_in_parent_state",
			blocked: []common.Address{user},
			txs:     []*types.Transaction{userTx},
		},
		{
			name: "blocked_in_same_block",
			txs: []*types.Transaction{
				newTx(adminKey, txblocklist.ContractAddress, setBlocked),
				userTx,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := params.Copy(params.TestChainConfig)
			params.GetExtra(&config).GenesisPrecompiles = extras.Precompiles{
				txblocklist.ConfigKey: txblocklist.NewConfig(new(uint64(0)), []common.Address{admin}, test.blocked, nil),
			}
			funded := types.Account{Balance: big.NewInt(ethparams.Ether)}
			gspec := &Genesis{
				Config:   &config,
				Alloc:    types.GenesisAlloc{admin: funded, user: funded},
				GasLimit: params.GetExtra(&config).FeeConfig.GasLimit.Uint64(),
			}
			blockchain, err := NewBlockChain(rawdb.NewMemoryDatabase(), DefaultCacheConfig, gspec, dummy.NewCoinbaseFaker(), vm.Config{}, common.Hash{}, false)
			require.NoError(t, err, "NewBlockChain()")
			defer blockchain.Stop()

			block := GenerateBadBlock(gspec.ToBlock(), dummy.NewCoinbaseFaker(), test.txs, gspec.Config)
			_, err = blockchain.InsertChain(types.Blocks{block})
			require.ErrorIsf(t, err, vmerrors.ErrSenderAddressBlocked, "%T.InsertChain()", blockchain)
		})
	}
}
