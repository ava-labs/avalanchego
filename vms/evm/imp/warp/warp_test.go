// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package warp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/ava-labs/avalanchego/codec"
	"github.com/ava-labs/avalanchego/graft/evm/precompileconfig"
	"github.com/ava-labs/avalanchego/graft/evm/predicate"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/snow/snowtest"
	"github.com/ava-labs/avalanchego/snow/validators"
	"github.com/ava-labs/avalanchego/snow/validators/validatorstest"
	"github.com/ava-labs/avalanchego/utils"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/set"
	"github.com/ava-labs/avalanchego/vms/evm/imp/warp/warptest"
	"github.com/ava-labs/avalanchego/vms/platformvm/warp/payload"

	corethwarp "github.com/ava-labs/avalanchego/graft/coreth/precompile/contracts/warp"
	safemath "github.com/ava-labs/avalanchego/utils/math"
	avalanchewarp "github.com/ava-labs/avalanchego/vms/platformvm/warp"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m, goleak.IgnoreCurrent())
}

func newHash(tb testing.TB) (*avalanchewarp.UnsignedMessage, *payload.Hash) {
	p, err := payload.NewHash(
		ids.GenerateTestID(),
	)
	require.NoError(tb, err, "payload.NewHash()")

	m, err := avalanchewarp.NewUnsignedMessage(constants.UnitTestID, snowtest.XChainID, p.Bytes())
	require.NoError(tb, err, "warp.NewUnsignedMessage()")
	return m, p
}

func newAddressedCall(tb testing.TB) (*avalanchewarp.UnsignedMessage, *payload.AddressedCall) {
	p, err := payload.NewAddressedCall(
		utils.RandomBytes(20),
		[]byte("test"),
	)
	require.NoError(tb, err, "payload.NewAddressedCall()")

	m, err := avalanchewarp.NewUnsignedMessage(constants.UnitTestID, snowtest.XChainID, p.Bytes())
	require.NoError(tb, err, "warp.NewUnsignedMessage()")
	return m, p
}

// newSendWarpMessageLog returns the log emitted by the warp precompile when
// sending msg.
func newSendWarpMessageLog(tb testing.TB, msg []byte) *types.Log {
	topics, data, err := corethwarp.PackSendWarpMessageEvent(common.Address{}, common.Hash{}, msg)
	require.NoErrorf(tb, err, "warp.PackSendWarpMessageEvent(..., %d bytes)", len(msg))
	return &types.Log{
		Address: corethwarp.ContractAddress,
		Topics:  topics,
		Data:    data,
	}
}

func TestFromReceipts(t *testing.T) {
	var (
		hash, _ = newHash(t)
		call, _ = newAddressedCall(t)

		warpHash = newSendWarpMessageLog(t, hash.Bytes())
		warpCall = newSendWarpMessageLog(t, call.Bytes())
		otherLog = &types.Log{
			Address: common.Address{1},
			Data:    []byte("not a warp message"),
		}
	)
	tests := []struct {
		name    string
		logs    [][]*types.Log
		want    []*avalanchewarp.UnsignedMessage
		wantErr error
	}{
		{
			name: "no_receipts",
		},
		{
			name: "no_logs",
			logs: [][]*types.Log{
				{},
			},
		},
		{
			name: "ignores_other_addresses",
			logs: [][]*types.Log{
				{otherLog},
			},
		},
		{
			name: "single_message",
			logs: [][]*types.Log{
				{warpHash},
			},
			want: []*avalanchewarp.UnsignedMessage{hash},
		},
		{
			name: "multiple_messages_in_order",
			logs: [][]*types.Log{
				{warpCall, otherLog, warpHash},
				{otherLog, warpCall},
			},
			want: []*avalanchewarp.UnsignedMessage{call, hash, call},
		},
		{
			name: "invalid_log_data",
			logs: [][]*types.Log{
				{
					// nil is not a valid warp message format.
					newSendWarpMessageLog(t, nil),
				},
			},
			wantErr: codec.ErrCantUnpackVersion,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			receipts := make([]*types.Receipt, len(test.logs))
			for i, logs := range test.logs {
				receipts[i] = &types.Receipt{
					Logs: logs,
				}
			}
			msgs, err := FromReceipts(receipts)
			require.ErrorIs(t, err, test.wantErr, "FromReceipts()")
			require.Equal(t, test.want, msgs, "FromReceipts()")
		})
	}
}

func TestVerifyBlock(t *testing.T) {
	var (
		vdrs = warptest.NewValidators(t, warptest.WithMinimum(2))

		msg, _           = newAddressedCall(t)
		validPredicate   = predicate.New(vdrs.Sign(t, msg).Bytes())
		invalidPredicate = predicate.New(warptest.IncorrectlySign(t, msg).Bytes())

		validTx = types.NewTx(&types.DynamicFeeTx{
			AccessList: types.AccessList{
				{Address: corethwarp.ContractAddress, StorageKeys: validPredicate},
			},
		})
		invalidTx = types.NewTx(&types.DynamicFeeTx{
			AccessList: types.AccessList{
				{Address: corethwarp.ContractAddress, StorageKeys: invalidPredicate},
			},
		})
		twoInvalidTx = types.NewTx(&types.DynamicFeeTx{
			AccessList: types.AccessList{
				{Address: corethwarp.ContractAddress, StorageKeys: invalidPredicate},
				{Address: corethwarp.ContractAddress, StorageKeys: invalidPredicate},
			},
		})
		mixedTx = types.NewTx(&types.DynamicFeeTx{
			AccessList: types.AccessList{
				{Address: corethwarp.ContractAddress, StorageKeys: validPredicate},
				{Address: corethwarp.ContractAddress, StorageKeys: invalidPredicate},
				{Address: corethwarp.ContractAddress, StorageKeys: invalidPredicate},
				{Address: corethwarp.ContractAddress, StorageKeys: validPredicate},
			},
		})
	)
	tests := []struct {
		name         string
		blockContext *block.Context
		txs          []*types.Transaction
		want         predicate.BlockResults
		wantErr      error
	}{
		{
			name:         "no_predicates",
			blockContext: &block.Context{},
			txs: []*types.Transaction{
				types.NewTx(&types.DynamicFeeTx{}),
			},
		},
		{
			name: "no_predicates_no_context",
			txs: []*types.Transaction{
				types.NewTx(&types.DynamicFeeTx{}),
			},
		},
		{
			name:         "filtered_predicates",
			blockContext: &block.Context{},
			txs: []*types.Transaction{
				types.NewTx(&types.DynamicFeeTx{
					AccessList: types.AccessList{
						{Address: common.Address{1}, StorageKeys: validPredicate},
					},
				}),
			},
		},
		{
			name: "missing_block_context",
			txs: []*types.Transaction{
				validTx,
			},
			wantErr: errNoBlockContext,
		},
		{
			name:         "one_tx_one_address_one_predicate",
			blockContext: &block.Context{},
			txs: []*types.Transaction{
				validTx,
			},
			want: predicate.BlockResults{
				validTx.Hash(): {
					corethwarp.ContractAddress: set.NewBits(),
				},
			},
		},
		{
			name:         "one_tx_one_address_one_invalid_predicate",
			blockContext: &block.Context{},
			txs: []*types.Transaction{
				invalidTx,
			},
			want: predicate.BlockResults{
				invalidTx.Hash(): {
					corethwarp.ContractAddress: set.NewBits(0),
				},
			},
		},
		{
			name:         "one_address_multiple_invalid_predicates",
			blockContext: &block.Context{},
			txs: []*types.Transaction{
				twoInvalidTx,
			},
			want: predicate.BlockResults{
				twoInvalidTx.Hash(): {
					corethwarp.ContractAddress: set.NewBits(0, 1),
				},
			},
		},
		{
			name:         "one_address_mixed_predicates",
			blockContext: &block.Context{},
			txs: []*types.Transaction{
				mixedTx,
			},
			want: predicate.BlockResults{
				mixedTx.Hash(): {
					corethwarp.ContractAddress: set.NewBits(1, 2),
				},
			},
		},
		{
			name:         "multiple_txs",
			blockContext: &block.Context{},
			txs: []*types.Transaction{
				validTx,
				invalidTx,
			},
			want: predicate.BlockResults{
				validTx.Hash(): {
					corethwarp.ContractAddress: set.NewBits(),
				},
				invalidTx.Hash(): {
					corethwarp.ContractAddress: set.NewBits(0),
				},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			snowContext := snowtest.Context(t, snowtest.CChainID)
			warptest.SetValidators(t, snowContext, vdrs)

			got, err := VerifyBlock(snowContext, test.blockContext, Config{}, test.txs)
			require.ErrorIs(t, err, test.wantErr, "VerifyBlock()")
			require.Equal(t, test.want, got, "VerifyBlock()")
		})
	}
}

func TestVerifyBlockConfig(t *testing.T) {
	var (
		localSubnetID = ids.GenerateTestID()
		local         = warptest.NewValidators(t, warptest.WithMinimum(100))
		primary       = warptest.NewValidators(t, warptest.WithMinimum(100))
		otherSubnetID = ids.GenerateTestID()
		otherChainID  = ids.GenerateTestID()
		other         = warptest.NewValidators(t, warptest.WithMinimum(100))
	)
	newContext := func(t *testing.T, err error, omitOtherSet bool) *snow.Context {
		t.Helper()
		snowContext := snowtest.Context(t, snowtest.CChainID)
		snowContext.SubnetID = localSubnetID
		vdrState, ok := snowContext.ValidatorState.(*validatorstest.State)
		require.Truef(t, ok, "unexpected type %T for validator state", snowContext.ValidatorState)
		getSubnetID := vdrState.GetSubnetIDF
		vdrState.GetSubnetIDF = func(ctx context.Context, chainID ids.ID) (ids.ID, error) {
			if chainID == otherChainID {
				return otherSubnetID, nil
			}
			return getSubnetID(ctx, chainID)
		}
		vdrState.GetWarpValidatorSetsF = func(context.Context, uint64) (map[ids.ID]validators.WarpSet, error) {
			if err != nil {
				return nil, err
			}
			sets := map[ids.ID]validators.WarpSet{
				localSubnetID:              local.WarpSet(),
				constants.PrimaryNetworkID: primary.WarpSet(),
			}
			if !omitOtherSet {
				sets[otherSubnetID] = other.WarpSet()
			}
			return sets, nil
		}
		return snowContext
	}
	// numSigners of 0 signs with every validator.
	newTx := func(t *testing.T, sourceChainID ids.ID, signers *warptest.Validators, numSigners int) *types.Transaction {
		t.Helper()
		p, err := payload.NewAddressedCall(utils.RandomBytes(20), []byte("test"))
		require.NoError(t, err, "payload.NewAddressedCall()")
		msg, err := avalanchewarp.NewUnsignedMessage(constants.UnitTestID, sourceChainID, p.Bytes())
		require.NoError(t, err, "warp.NewUnsignedMessage()")

		var signed *avalanchewarp.Message
		if numSigners == 0 {
			signed = signers.Sign(t, msg)
		} else {
			signed = signers.SignWith(t, msg, numSigners)
		}
		return types.NewTx(&types.DynamicFeeTx{
			AccessList: types.AccessList{
				{Address: corethwarp.ContractAddress, StorageKeys: predicate.New(signed.Bytes())},
			},
		})
	}

	tests := []struct {
		name          string
		sourceChainID ids.ID
		signers       *warptest.Validators
		numSigners    int
		cfg           Config
		omitOtherSet  bool
		wantValid     bool
	}{
		{
			name:          "default_quorum_met",
			sourceChainID: snowtest.XChainID,
			signers:       local,
			numSigners:    67,
			wantValid:     true,
		},
		{
			name:          "default_quorum_missed",
			sourceChainID: snowtest.XChainID,
			signers:       local,
			numSigners:    66,
		},
		{
			name:          "custom_quorum_met",
			sourceChainID: snowtest.XChainID,
			signers:       local,
			numSigners:    80,
			cfg:           Config{QuorumNumerator: 80},
			wantValid:     true,
		},
		{
			name:          "custom_quorum_missed",
			sourceChainID: snowtest.XChainID,
			signers:       local,
			numSigners:    79,
			cfg:           Config{QuorumNumerator: 80},
		},
		{
			name:          "primary_source_local_signers",
			sourceChainID: snowtest.XChainID,
			signers:       local,
			wantValid:     true,
		},
		{
			name:          "primary_source_primary_signers_not_required",
			sourceChainID: snowtest.XChainID,
			signers:       primary,
		},
		{
			name:          "primary_signers_required_met",
			sourceChainID: snowtest.XChainID,
			signers:       primary,
			cfg:           Config{RequirePrimaryNetworkSigners: true},
			wantValid:     true,
		},
		{
			name:          "primary_signers_required_missed",
			sourceChainID: snowtest.XChainID,
			signers:       local,
			cfg:           Config{RequirePrimaryNetworkSigners: true},
		},
		{
			name:          "p_chain_exempt",
			sourceChainID: constants.PlatformChainID,
			signers:       local,
			cfg:           Config{RequirePrimaryNetworkSigners: true},
			wantValid:     true,
		},
		{
			name:          "unknown_source_chain",
			sourceChainID: ids.GenerateTestID(),
			signers:       local,
		},
		{
			name:          "other_subnet_own_signers",
			sourceChainID: otherChainID,
			signers:       other,
			wantValid:     true,
		},
		{
			name:          "other_subnet_local_signers",
			sourceChainID: otherChainID,
			signers:       local,
		},
		{
			name:          "other_subnet_own_signers_primary_required",
			sourceChainID: otherChainID,
			signers:       other,
			cfg:           Config{RequirePrimaryNetworkSigners: true},
			wantValid:     true,
		},
		{
			name:          "other_subnet_missing_set",
			sourceChainID: otherChainID,
			signers:       other,
			omitOtherSet:  true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tx := newTx(t, test.sourceChainID, test.signers, test.numSigners)
			got, err := VerifyBlock(newContext(t, nil, test.omitOtherSet), &block.Context{}, test.cfg, []*types.Transaction{tx})
			require.NoError(t, err, "VerifyBlock()")

			want := set.NewBits(0)
			if test.wantValid {
				want = set.NewBits()
			}
			require.Equal(t, predicate.BlockResults{
				tx.Hash(): {corethwarp.ContractAddress: want},
			}, got, "VerifyBlock()")
		})
	}

	t.Run("validator_sets_error", func(t *testing.T) {
		errTest := errors.New("test")
		tx := newTx(t, snowtest.XChainID, local, 0)
		got, err := VerifyBlock(newContext(t, errTest, false), &block.Context{}, Config{}, []*types.Transaction{tx})
		require.ErrorIs(t, err, errTest, "VerifyBlock()")
		require.Nil(t, got, "VerifyBlock()")
	})
}

func BenchmarkVerifyBlock(b *testing.B) {
	// The aggregate signature size barely affects verification time, so the
	// number of signers is held fixed.
	const numSigners = 10

	vdrs := warptest.NewValidators(b, warptest.WithMinimum(numSigners))
	snowContext := snowtest.Context(b, snowtest.CChainID)
	warptest.SetValidators(b, snowContext, vdrs)
	blockContext := &block.Context{}

	msg, _ := newAddressedCall(b)
	pred := predicate.New(vdrs.Sign(b, msg).Bytes())
	for _, numTxs := range []int{1, 10, 100} {
		for _, predicatesPerTx := range []int{1, 10, 100} {
			b.Run(fmt.Sprintf("txs=%d/predicates_per_tx=%d", numTxs, predicatesPerTx), func(b *testing.B) {
				accessList := make(types.AccessList, predicatesPerTx)
				for i := range accessList {
					accessList[i] = types.AccessTuple{
						Address:     corethwarp.ContractAddress,
						StorageKeys: pred,
					}
				}

				txs := make([]*types.Transaction, numTxs)
				for i := range txs {
					// A unique nonce gives every transaction a distinct hash,
					// matching the per-tx work of a real block.
					txs[i] = types.NewTx(&types.DynamicFeeTx{
						Nonce:      uint64(i),
						AccessList: accessList,
					})
				}

				// Confirm the predicates verify before timing, so the benchmark
				// measures the success path rather than an early failure.
				results, err := VerifyBlock(snowContext, blockContext, Config{}, txs)
				require.NoError(b, err, "VerifyBlock()")
				require.Len(b, results, numTxs, "VerifyBlock() results length")

				wantTxResults := predicate.PrecompileResults{
					corethwarp.ContractAddress: set.NewBits(),
				}
				for txHash, txResults := range results {
					require.Equalf(b, wantTxResults, txResults, "VerifyBlock()[%s] txResults", txHash)
				}

				for b.Loop() {
					_, _ = VerifyBlock(snowContext, blockContext, Config{}, txs)
				}

				predicates := numTxs * predicatesPerTx
				b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*predicates), "ns/predicate")
			})
		}
	}
}

// validatorSetTest describes a P-Chain validator set of numValidators and a
// message signed by the first numSigners of them.
type validatorSetTest struct {
	name                      string
	numValidators, numSigners int
	weight                    func(i int) uint64                                 // nil means 20
	publicKey                 func(all []*validators.Warp, i int) *bls.PublicKey // nil means the validator's own
	wantValid                 bool
	wantErr                   error
}

// validValidatorSetTests returns validator sets against which the signed
// message is valid.
func validValidatorSetTests() []validatorSetTest {
	const numSigners = 10
	heavySigners := func(i int) uint64 {
		if i < numSigners {
			return 10_000_000
		}
		return 20
	}

	var tests []validatorSetTest
	for _, n := range []int{10, 100, 1_000, 10_000} {
		tests = append(tests, validatorSetTest{
			name:          fmt.Sprintf("all_%d_validators_sign", n),
			numValidators: n,
			numSigners:    n,
			wantValid:     true,
		})
	}
	for _, n := range []int{100, 1_000, 10_000} {
		tests = append(tests,
			validatorSetTest{
				name:          fmt.Sprintf("%d_heavy_signers_of_%d", numSigners, n),
				numValidators: n,
				numSigners:    numSigners,
				weight:        heavySigners,
				wantValid:     true,
			},
			validatorSetTest{
				name:          fmt.Sprintf("%d_heavy_signers_of_%d_others_without_public_key", numSigners, n),
				numValidators: n,
				numSigners:    numSigners,
				weight:        heavySigners,
				publicKey: func(all []*validators.Warp, i int) *bls.PublicKey {
					if i < numSigners {
						return all[i].PublicKey
					}
					return nil
				},
				wantValid: true,
			},
			validatorSetTest{
				name:          fmt.Sprintf("%d_signers_of_%d_with_repeated_public_keys", numSigners, n),
				numValidators: n,
				numSigners:    numSigners,
				publicKey: func(all []*validators.Warp, i int) *bls.PublicKey {
					return all[i%numSigners].PublicKey
				},
				wantValid: true,
			},
		)
	}
	return tests
}

// setup returns a context serving test's validator set, flattened as the
// P-Chain would, and msg signed by the first test.numSigners of all.
func (test validatorSetTest) setup(
	tb testing.TB,
	all *warptest.Validators,
	msg *avalanchewarp.UnsignedMessage,
) (*precompileconfig.PredicateContext, predicate.Predicate) {
	tb.Helper()

	canonical := all.WarpSet().Validators
	vdrs := make(map[ids.NodeID]*validators.GetValidatorOutput, test.numValidators)
	for i, vdr := range canonical[:test.numValidators] {
		out := &validators.GetValidatorOutput{
			NodeID:    vdr.NodeIDs[0],
			PublicKey: vdr.PublicKey,
			Weight:    20,
		}
		if test.weight != nil {
			out.Weight = test.weight(i)
		}
		if test.publicKey != nil {
			out.PublicKey = test.publicKey(canonical, i)
		}
		vdrs[out.NodeID] = out
	}
	warpSet, err := validators.FlattenValidatorSet(vdrs)

	snowContext := snowtest.Context(tb, snowtest.CChainID)
	vdrState, ok := snowContext.ValidatorState.(*validatorstest.State)
	require.Truef(tb, ok, "unexpected type %T for validator state", snowContext.ValidatorState)
	vdrState.GetWarpValidatorSetsF = func(context.Context, uint64) (map[ids.ID]validators.WarpSet, error) {
		if err != nil {
			return nil, err
		}
		return map[ids.ID]validators.WarpSet{snowContext.SubnetID: warpSet}, nil
	}
	pc := &precompileconfig.PredicateContext{
		SnowCtx:            snowContext,
		ProposerVMBlockCtx: &block.Context{},
	}
	return pc, predicate.New(all.SignWith(tb, msg, test.numSigners).Bytes())
}

func TestVerifyMessageValidatorSets(t *testing.T) {
	all := warptest.NewValidators(t, warptest.WithMinimum(10_000))
	msg, _ := newAddressedCall(t)

	tests := append(validValidatorSetTests(),
		validatorSetTest{
			name:          "more_signers_than_validators",
			numValidators: 100,
			numSigners:    101,
		},
		validatorSetTest{
			name:       "no_validators",
			numSigners: 1,
		},
		validatorSetTest{
			name:          "weight_overflow",
			numValidators: 2,
			numSigners:    1,
			weight:        func(int) uint64 { return math.MaxUint64 },
			wantErr:       safemath.ErrOverflow,
		},
	)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pc, pred := test.setup(t, all, msg)
			got, err := verifyMessage(pc, Config{}, pred)
			require.ErrorIs(t, err, test.wantErr, "verifyMessage()")
			require.Equal(t, test.wantValid, got, "verifyMessage()")
		})
	}
}

// granite implements [precompileconfig.Rules].
type granite bool

func (granite) IsDurangoActivated() bool   { return true }
func (g granite) IsGraniteActivated() bool { return bool(g) }

// BenchmarkVerifyMessage reports the gas charged for a Warp predicate against
// the time taken to verify it.
func BenchmarkVerifyMessage(b *testing.B) {
	all := warptest.NewValidators(b, warptest.WithMinimum(10_000))
	msg, _ := newAddressedCall(b)

	for _, test := range validValidatorSetTests() {
		pc, pred := test.setup(b, all, msg)
		for _, fork := range []struct {
			name  string
			rules granite
		}{
			{"fortuna", false},
			{"granite", true},
		} {
			b.Run(fork.name+"/"+test.name, func(b *testing.B) {
				gas, err := (&corethwarp.Config{}).PredicateGas(pred, fork.rules)
				require.NoError(b, err, "PredicateGas()")
				valid, err := verifyMessage(pc, Config{}, pred)
				require.NoError(b, err, "verifyMessage()")
				require.True(b, valid, "verifyMessage()")

				for b.Loop() {
					_, _ = verifyMessage(pc, Config{}, pred)
				}
				b.ReportMetric(float64(gas), "gas/op")
				b.ReportMetric(float64(gas)*float64(b.N)/b.Elapsed().Seconds()/1e6, "mgas/s")
			})
		}
	}
}
