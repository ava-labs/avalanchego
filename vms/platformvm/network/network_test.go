// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package network

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/snow/engine/enginetest"
	"github.com/ava-labs/avalanchego/snow/snowtest"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/components/gas"
	"github.com/ava-labs/avalanchego/vms/platformvm/config"
	"github.com/ava-labs/avalanchego/vms/platformvm/platform"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
	"github.com/ava-labs/avalanchego/vms/txs/mempool"

	pmempool "github.com/ava-labs/avalanchego/vms/platformvm/txs/mempool"
)

var (
	errTest = errors.New("test error")

	testConfig = config.Network{
		MaxValidatorSetStaleness:                    time.Second,
		TargetGossipSize:                            1,
		PushGossipNumValidators:                     1,
		PushGossipNumPeers:                          0,
		PushRegossipNumValidators:                   1,
		PushRegossipNumPeers:                        0,
		PushGossipDiscardedCacheSize:                1,
		PushGossipMaxRegossipFrequency:              time.Second,
		PushGossipFrequency:                         time.Second,
		PullGossipFrequency:                         time.Second,
		PullGossipThrottlingPeriod:                  time.Second,
		ExpectedBloomFilterElements:                 10,
		ExpectedBloomFilterFalsePositiveProbability: .1,
		MaxBloomFilterFalsePositiveProbability:      .5,
	}
)

var _ TxVerifier = (*testTxVerifier)(nil)

type testTxVerifier struct {
	err error
}

func (t testTxVerifier) VerifyTx(*platform.Tx) error {
	return t.err
}

func TestNetworkIssueTxFromRPC(t *testing.T) {
	type test struct {
		name         string
		mempool      *pmempool.Mempool
		txVerifier   testTxVerifier
		expectGossip bool
		tx           *platform.Tx
		expectedErr  error
	}

	tests := []test{
		{
			name: "mempool has transaction",
			mempool: func() *pmempool.Mempool {
				mempool, err := pmempool.New(
					"",
					gas.Dimensions{1, 1, 1, 1},
					1_000_000,
					snowtest.AVAXAssetID,
					prometheus.NewRegistry(),
				)
				require.NoError(t, err)
				require.NoError(t, mempool.Add(&platform.Tx{
					Unsigned: &platform.BaseTx{
						BaseTx: avax.BaseTx{
							Ins: []*avax.TransferableInput{
								{
									Asset: avax.Asset{
										ID: snowtest.AVAXAssetID,
									},
									In: &secp256k1fx.TransferInput{
										Amt: 1,
									},
								},
							},
						},
					},
				}))
				return mempool
			}(),
			tx: &platform.Tx{
				Unsigned: &platform.BaseTx{
					BaseTx: avax.BaseTx{
						Ins: []*avax.TransferableInput{
							{
								Asset: avax.Asset{
									ID: snowtest.AVAXAssetID,
								},
								In: &secp256k1fx.TransferInput{
									Amt: 1,
								},
							},
						},
					},
				},
			},
			expectedErr: mempool.ErrDuplicateTx,
		},
		{
			name: "transaction marked as dropped in mempool",
			mempool: func() *pmempool.Mempool {
				mempool, err := pmempool.New(
					"",
					gas.Dimensions{1, 1, 1, 1},
					1_000_000,
					snowtest.AVAXAssetID,
					prometheus.NewRegistry(),
				)
				require.NoError(t, err)
				mempool.MarkDropped(ids.Empty, errTest)
				return mempool
			}(),
			tx: &platform.Tx{
				Unsigned: &platform.BaseTx{
					BaseTx: avax.BaseTx{
						Ins: []*avax.TransferableInput{
							{
								Asset: avax.Asset{
									ID: snowtest.AVAXAssetID,
								},
								In: &secp256k1fx.TransferInput{
									Amt: 1,
								},
							},
						},
					},
				},
			},
			expectedErr: errTest,
		},
		{
			name: "tx dropped",
			mempool: func() *pmempool.Mempool {
				mempool, err := pmempool.New(
					"",
					gas.Dimensions{1, 1, 1, 1},
					1_000_000,
					snowtest.AVAXAssetID,
					prometheus.NewRegistry(),
				)
				require.NoError(t, err)
				return mempool
			}(),
			txVerifier: testTxVerifier{err: errTest},
			tx: &platform.Tx{
				Unsigned: &platform.BaseTx{
					BaseTx: avax.BaseTx{
						Ins: []*avax.TransferableInput{
							{
								Asset: avax.Asset{
									ID: snowtest.AVAXAssetID,
								},
								In: &secp256k1fx.TransferInput{
									Amt: 1,
								},
							},
						},
					},
				},
			},
			expectedErr: errTest,
		},
		{
			name: "tx conflicts",
			mempool: func() *pmempool.Mempool {
				mempool, err := pmempool.New(
					"",
					gas.Dimensions{1, 1, 1, 1},
					1_000_000,
					snowtest.AVAXAssetID,
					prometheus.NewRegistry(),
				)
				require.NoError(t, err)

				tx := &platform.Tx{
					Unsigned: &platform.BaseTx{
						BaseTx: avax.BaseTx{
							Ins: []*avax.TransferableInput{
								{
									Asset: avax.Asset{
										ID: snowtest.AVAXAssetID,
									},
									In: &secp256k1fx.TransferInput{
										Amt: 1,
									},
								},
							},
						},
					},
				}

				require.NoError(t, mempool.Add(tx))
				return mempool
			}(),
			tx: func() *platform.Tx {
				tx := &platform.Tx{
					Unsigned: &platform.BaseTx{
						BaseTx: avax.BaseTx{
							Ins: []*avax.TransferableInput{
								{
									Asset: avax.Asset{
										ID: snowtest.AVAXAssetID,
									},
									In: &secp256k1fx.TransferInput{
										Amt: 1,
									},
								},
							},
						},
					},
					TxID: ids.GenerateTestID(),
				}
				return tx
			}(),
			expectedErr: mempool.ErrConflictsWithOtherTx,
		},
		{
			name: "mempool gas capacity exceeded",
			mempool: func() *pmempool.Mempool {
				m, err := pmempool.New(
					"",
					gas.Dimensions{1, 1, 1, 1},
					0,
					snowtest.AVAXAssetID,
					prometheus.NewRegistry(),
				)
				require.NoError(t, err)

				return m
			}(),
			tx: func() *platform.Tx {
				return &platform.Tx{
					Unsigned: &platform.BaseTx{
						BaseTx: avax.BaseTx{
							Ins: []*avax.TransferableInput{
								{
									Asset: avax.Asset{
										ID: snowtest.AVAXAssetID,
									},
									In: &secp256k1fx.TransferInput{
										Amt: 1,
									},
								},
							},
						},
					},
				}
			}(),
			expectedErr: pmempool.ErrNotEnoughGas,
		},
		{
			name: "happy path",
			mempool: func() *pmempool.Mempool {
				mempool, err := pmempool.New(
					"",
					gas.Dimensions{1, 1, 1, 1},
					1_000_000,
					snowtest.AVAXAssetID,
					prometheus.NewRegistry(),
				)
				require.NoError(t, err)
				return mempool
			}(),
			expectGossip: true,
			tx: &platform.Tx{
				Unsigned: &platform.BaseTx{
					BaseTx: avax.BaseTx{
						Ins: []*avax.TransferableInput{
							{
								Asset: avax.Asset{
									ID: snowtest.AVAXAssetID,
								},
								In: &secp256k1fx.TransferInput{
									Amt: 1,
								},
							},
						},
					},
				},
			},
			expectedErr: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)

			appSender := &enginetest.Sender{T: t}
			appSender.Default(true)
			var gossiped bool
			if tt.expectGossip {
				appSender.SendAppGossipF = func(context.Context, common.SendConfig, []byte) error {
					gossiped = true
					return nil
				}
			}

			snowCtx := snowtest.Context(t, ids.Empty)
			n, err := New(
				snowCtx.Log,
				snowCtx.NodeID,
				snowCtx.SubnetID,
				snowCtx.ValidatorState,
				tt.txVerifier,
				tt.mempool,
				false,
				appSender,
				nil,
				nil,
				nil,
				prometheus.NewRegistry(),
				testConfig,
			)
			require.NoError(err)

			err = n.IssueTxFromRPC(tt.tx)
			require.ErrorIs(err, tt.expectedErr)

			require.NoError(n.txPushGossiper.Gossip(t.Context()))
			require.Equal(tt.expectGossip, gossiped)
		})
	}
}
