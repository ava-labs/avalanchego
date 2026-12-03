// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package core

import (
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
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/allowlist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/deployerallowlist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txallowlist"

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

// TestPrecompileReenabledInDisableBlock disables a precompile and enables it
// again with a new admin. When both upgrades fall in one block, the disable
// and the re-enable run back to back in [ApplyPrecompileActivations]. The new
// config must start from empty storage under every state scheme, so the old
// admin loses its role and every scheme computes the root the blocks were
// built with on HashDB.
func TestPrecompileReenabledInDisableBlock(t *testing.T) {
	tests := []struct {
		name       string
		reenableAt uint64
	}{
		{
			name:       "same_block",
			reenableAt: 15, // block 2 at t=20 applies the disable at t=12 and this
		},
		{
			name:       "next_block",
			reenableAt: 25, // block 3 at t=30 applies this
		},
	}
	for _, tt := range tests {
		for _, scheme := range schemes {
			t.Run(tt.name+"/"+scheme, func(t *testing.T) {
				var (
					key, _   = crypto.HexToECDSA("b71c71a67e1177ad4e901695e1b4b9ee17ae16c6668d313eac2f96dbcda3f291")
					addr     = crypto.PubkeyToAddress(key.PublicKey)
					oldAdmin = common.HexToAddress("0x1111111111111111111111111111111111111111")
					newAdmin = common.HexToAddress("0x2222222222222222222222222222222222222222")
					config   = params.Copy(params.TestChainConfig)
				)
				params.GetExtra(&config).PrecompileUpgrades = []extras.PrecompileUpgrade{
					{Config: deployerallowlist.NewConfig(utils.PointerTo[uint64](10), []common.Address{oldAdmin}, nil, nil)},
					{Config: deployerallowlist.NewDisableConfig(utils.PointerTo[uint64](12))},
					{Config: deployerallowlist.NewConfig(utils.PointerTo(tt.reenableAt), []common.Address{newAdmin}, nil, nil)},
				}
				gspec := &Genesis{
					Config: &config,
					Alloc:  types.GenesisAlloc{addr: {Balance: big.NewInt(ethparams.Ether)}},
				}

				// GenerateChainWithGenesis builds the blocks on HashDB, so their
				// header roots are the HashDB roots.
				signer := types.LatestSigner(gspec.Config)
				_, blocks, _, err := GenerateChainWithGenesis(gspec, dummy.NewCoinbaseFaker(), 3, 10, func(_ int, gen *BlockGen) {
					tx, err := types.SignTx(types.NewTx(&types.DynamicFeeTx{
						ChainID:   gspec.Config.ChainID,
						Nonce:     gen.TxNonce(addr),
						To:        &common.Address{1},
						Value:     big.NewInt(1),
						Gas:       ethparams.TxGas,
						GasFeeCap: big.NewInt(300 * ethparams.GWei),
					}), signer, key)
					require.NoError(t, err)
					gen.AddTx(tx)
				})
				require.NoError(t, err)

				cacheConfig := DefaultCacheConfigWithScheme(scheme)
				cacheConfig.ChainDataDir = t.TempDir()
				blockchain, err := createBlockChain(rawdb.NewMemoryDatabase(), cacheConfig, gspec, common.Hash{})
				require.NoError(t, err)
				defer blockchain.Stop()

				n, err := blockchain.InsertChain(blocks)
				require.NoError(t, err, "inserting block %d", n+1)

				statedb, err := blockchain.StateAt(blocks[len(blocks)-1].Root())
				require.NoError(t, err)
				require.Equal(t, allowlist.NoRole, deployerallowlist.GetContractDeployerAllowListStatus(statedb, oldAdmin))
				require.Equal(t, allowlist.AdminRole, deployerallowlist.GetContractDeployerAllowListStatus(statedb, newAdmin))
			})
		}
	}
}
