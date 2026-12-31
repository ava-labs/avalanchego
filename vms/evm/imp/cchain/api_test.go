// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package cchain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/event"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/database/prefixdb"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/snow/snowtest"
	"github.com/ava-labs/avalanchego/utils/crypto/secp256k1"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/evm/cmputils"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
	"github.com/ava-labs/avalanchego/vms/evm/imp/cchain/libevm/customtypes"
	"github.com/ava-labs/avalanchego/vms/evm/imp/cchain/synchronoustest"
	"github.com/ava-labs/avalanchego/vms/evm/imp/cchain/tx"
	"github.com/ava-labs/avalanchego/vms/evm/imp/cchain/tx/txtest"
	"github.com/ava-labs/avalanchego/vms/evm/imp/cchain/txpool"
	"github.com/ava-labs/avalanchego/vms/evm/sae"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"
)

// TestIssueTxRejectsInvalidTransaction asserts that [Client.IssueTx] surfaces
// an error from the transaction pool's verification pipeline.
func TestIssueTxRejectsInvalidTransaction(t *testing.T) {
	ctx, sut := newSUT(t)

	sk := txtest.NewKey(t) // sk is NOT funded.
	w := newWallet(sk, sut.ctx, sut.Client)
	stx := w.newMinimalTx(t)

	err := sut.IssueTx(ctx, stx)
	require.ErrorContainsf(t, err, errIssuingTx.Error(), "%T.IssueTx()", sut.Client)
}

// TestIssueTxConcurrent issues multiple [tx.Export] transactions through
// [Client.IssueTx] simultaneously.
//
// This is a regression test ensuring that the txpool does not concurrently
// access a statedb instance.
//
// This test is best run with the race detector enabled.
func TestIssueTxConcurrent(t *testing.T) {
	const numConcurrentTxs = 2

	// Each tx uses a different key so that they don't conflict.
	keys := make([]*secp256k1.PrivateKey, numConcurrentTxs)
	addrs := make([]common.Address, numConcurrentTxs)
	for i := range keys {
		keys[i] = txtest.NewKey(t)
		addrs[i] = keys[i].EthAddress()
	}
	ctx, sut := newSUT(t, withMaxAllocFor(addrs...))

	txs := make([]*tx.Tx, numConcurrentTxs)
	for i, sk := range keys {
		const (
			txFee          = 1
			exportedAmount = 1
		)
		// Export transactions are validated against the statedb, so they must
		// be used rather than Import transactions here.
		txs[i], _ = newWallet(sk, sut.ctx, sut.Client).newExportTx(
			t,
			snowtest.XChainID,
			txFee,
			txtest.NewTransferOutput(exportedAmount, sk.Address()),
		)
	}

	var (
		done sync.WaitGroup
		errs = make([]error, numConcurrentTxs)
	)
	for i, stx := range txs {
		done.Go(func() {
			errs[i] = sut.IssueTx(ctx, stx)
		})
	}
	done.Wait()

	for i, stx := range txs {
		require.NoErrorf(t, errs[i], "%T.IssueTx(txs[%d])", sut.Client, i)
		require.Truef(t, sut.pending.Has(stx.ID()), "%T.Has(txs[%d])", sut.pending, i)
	}
}

// TestGetTxNotFound asserts that [Client.GetTx] surfaces an error when the
// requested tx has never been accepted.
func TestGetTxNotFound(t *testing.T) {
	ctx, sut := newSUT(t)

	_, _, err := sut.GetTx(ctx, ids.GenerateTestID())
	require.ErrorContainsf(t, err, errFetchingTx.Error(), "%T.GetTx()", sut.Client)
}

// TestAwaitTxAccepted asserts that [Client.AwaitTxAccepted] keeps polling while
// the tx is unknown and returns once the tx is accepted.
func TestAwaitTxAccepted(t *testing.T) {
	sk := txtest.NewKey(t)
	ctx, sut := newSUT(t, withMaxAllocFor(sk.EthAddress()))

	stx := newWallet(sk, sut.ctx, sut.Client).newMinimalTx(t)
	t.Run("before_accept", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		err := sut.AwaitTxAccepted(ctx, stx.ID(), time.Millisecond)
		require.ErrorIsf(t, err, context.DeadlineExceeded, "%T.AwaitTxAccepted()", sut.Client)
	})

	require.NoErrorf(t, sut.IssueTx(ctx, stx), "%T.IssueTx()", sut.Client)
	blk := sut.BuildVerifyAccept(ctx, t)
	t.Run("after_accept", func(t *testing.T) {
		err := sut.AwaitTxAccepted(ctx, stx.ID(), time.Millisecond)
		require.NoErrorf(t, err, "%T.AwaitTxAccepted()", sut.Client)
		sut.assertTxAccepted(ctx, t, stx, blk.NumberU64())
	})
}

// TestIssueAfterAwaitTxAccepted asserts that once [Client.AwaitTxAccepted]
// returns, the next tx from the same account is accepted by the txpool.
func TestIssueAfterAwaitTxAccepted(t *testing.T) {
	sk := txtest.NewKey(t)
	ctx, sut := newSUT(t, withMaxAllocFor(sk.EthAddress()))
	w := newWallet(sk, sut.ctx, sut.Client)

	// A tx is indexed shortly before its block is marked as executed. Issuing
	// many txs makes it likely that a regression issues one in that window.
	for i := range 30 {
		stx := w.newMinimalTx(t)
		require.NoErrorf(t, sut.IssueTx(ctx, stx), "%T.IssueTx(txs[%d])", sut.Client, i)
		sut.BuildVerifyAccept(ctx, t)
		require.NoErrorf(t, sut.AwaitTxAccepted(ctx, stx.ID(), time.Millisecond), "%T.AwaitTxAccepted(txs[%d])", sut.Client, i)
	}
}

// withoutEvents is a [txpool.Backend] that never sends post-execution events.
type withoutEvents struct {
	*sae.VM
}

func (withoutEvents) SubscribeChainHeadEvent(ch chan<- core.ChainHeadEvent) event.Subscription {
	return new(event.FeedOf[core.ChainHeadEvent]).Subscribe(ch)
}

// TestTxpoolVerifiesLastExecutedState asserts that the txpool verifies against
// the last executed state even when it never receives post-execution events.
// APIs such as eth_getTransactionCount report a block as executed before the
// pool receives its event.
func TestTxpoolVerifiesLastExecutedState(t *testing.T) {
	sk := txtest.NewKey(t)
	ctx, sut := newSUT(t, withMaxAllocFor(sk.EthAddress()))
	w := newWallet(sk, sut.ctx, sut.Client)

	pool, err := txpool.New(sut.ctx, sut.chainConfig, txpool.NewPending(), withoutEvents{sut.VM.VM}, 1)
	require.NoError(t, err, "txpool.New()")
	t.Cleanup(pool.Close)

	sut.issueAndExecute(ctx, t, w.newMinimalTx(t))
	require.NoErrorf(t, pool.Add(w.newMinimalTx(t)), "%T.Add()", pool)
}

// TestGetAllUTXOs asserts that [Client.GetAllUTXOs] yields each seeded UTXO
// exactly once.
func TestGetAllUTXOs(t *testing.T) {
	ctx, sut := newSUT(t)

	sourceChain := sut.ctx.XChainID
	// Two full pages cross one page boundary. Because the last page is full,
	// one more request is needed, and it returns no UTXOs.
	const numUTXOs uint64 = 2 * maxGetUTXOsLimit
	want := make([]*avax.UTXO, numUTXOs)
	addr := txtest.NewKey(t).Address()
	for i := range numUTXOs {
		want[i] = txtest.NewUTXO(i+1, sut.ctx.AVAXAssetID, addr)
	}
	sut.addUTXOs(t, sut.ctx.ChainID, sourceChain, want...)

	got, err := sut.Client.GetAllUTXOs(ctx, []ids.ShortID{addr}, sourceChain)
	require.NoErrorf(t, err, "%T.GetAllUTXOs()", sut.Client)
	// Comparing this many UTXOs field by field takes seconds under -race.
	byEncoding := cmp.Comparer(func(a, b *avax.UTXO) bool {
		return bytes.Equal(txtest.MarshalUTXO(t, a), txtest.MarshalUTXO(t, b))
	})
	if diff := cmp.Diff(want, got, txtest.UTXOCmpOpt(), byEncoding); diff != "" {
		t.Errorf("paginated UTXOs (-want +got):\n%s", diff)
	}
}

// TestRPCExtras verifies that the libevm hooks correctly populate block and
// header extras.
func TestRPCExtras(t *testing.T) {
	key := txtest.NewKey(t)
	ctx, sut := newSUT(t, withMaxAllocFor(key.EthAddress()))
	w := newWallet(key, sut.ctx, sut.Client)

	// A cross-chain export gives the built block non-empty extData, so
	// extDataHash and blockExtraData carry meaningful (non-default) values.
	blk := sut.issueAndExecute(ctx, t, w.newMinimalTx(t))

	var (
		blockNumber = hexutil.EncodeUint64(blk.NumberU64())
		eth         = blk.EthBlock()
		blockHash   = eth.Hash()
		extra       = customtypes.GetHeaderExtra(blk.Header())
	)
	require.NotNilf(t, extra.ExtDataGasUsed, "%T.ExtDataGasUsed", extra)
	require.NotNilf(t, extra.BlockGasCost, "%T.BlockGasCost", extra)
	require.NotNilf(t, extra.TimeMilliseconds, "%T.TimeMilliseconds", extra)
	require.NotNilf(t, extra.MinDelayExcess, "%T.MinDelayExcess", extra)
	require.NotNilf(t, extra.TargetExponent, "%T.TargetExponent", extra)
	require.NotNilf(t, extra.MinPriceExponent, "%T.MinPriceExponent", extra)
	require.NotNilf(t, extra.SettledHeight, "%T.SettledHeight", extra)
	require.NotNilf(t, extra.SettledGasUnix, "%T.SettledGasUnix", extra)
	require.NotNilf(t, extra.SettledGasNumerator, "%T.SettledGasNumerator", extra)
	require.NotNilf(t, extra.SettledExcess, "%T.SettledExcess", extra)
	wantHeaderExtras := map[string]string{
		"extDataHash":           extra.ExtDataHash.Hex(),
		"extDataGasUsed":        hexutil.EncodeBig(extra.ExtDataGasUsed),
		"blockGasCost":          hexutil.EncodeBig(extra.BlockGasCost),
		"timestampMilliseconds": hexutil.EncodeUint64(*extra.TimeMilliseconds),
		"minDelayExcess":        hexutil.EncodeUint64(uint64(*extra.MinDelayExcess)),
		"targetExponent":        hexutil.EncodeUint64(uint64(*extra.TargetExponent)),
		"minPriceExponent":      hexutil.EncodeUint64(uint64(*extra.MinPriceExponent)),
		"settledHeight":         hexutil.EncodeUint64(*extra.SettledHeight),
		"settledGasUnix":        hexutil.EncodeUint64(*extra.SettledGasUnix),
		"settledGasNumerator":   hexutil.EncodeUint64(*extra.SettledGasNumerator),
		"settledExcess":         hexutil.EncodeUint64(*extra.SettledExcess),
	}
	var numHeaderExtras int
	for _, f := range reflect.VisibleFields(reflect.TypeFor[customtypes.HeaderExtra]()) {
		if f.IsExported() {
			numHeaderExtras++
		}
	}
	require.Lenf(t, wantHeaderExtras, numHeaderExtras, "%T exported field count", extra)

	var (
		wantBlockExtras = maps.Clone(wantHeaderExtras)
		extData         = customtypes.BlockExtData(eth)
	)
	wantBlockExtras["blockExtraData"] = hexutil.Encode(extData)

	tests := []struct {
		method string
		args   []any
		want   map[string]string
	}{
		{
			method: "eth_getHeaderByNumber",
			args:   []any{blockNumber},
			want:   wantHeaderExtras,
		},
		{
			method: "eth_getHeaderByHash",
			args:   []any{blockHash},
			want:   wantHeaderExtras,
		},
		{
			method: "eth_getBlockByNumber",
			args:   []any{blockNumber, true},
			want:   wantBlockExtras,
		},
		{
			method: "eth_getBlockByHash",
			args:   []any{blockHash, true},
			want:   wantBlockExtras,
		},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			var got map[string]any
			err := sut.EthClient().CallContext(ctx, &got, tt.method, tt.args...)
			require.NoErrorf(t, err, "%s(%v)", tt.method, tt.args)
			for k, want := range tt.want {
				assert.Equalf(t, want, got[k], "field %q", k)
			}
		})
	}
}

// TestSynchronousRPCs serves the database written by the synchronous VM and
// requires every recorded JSON-RPC call to be answered identically.
func TestSynchronousRPCs(t *testing.T) {
	// The fixture's keys are relative to the VM's own database rather than to
	// the base database that contains it.
	fixture := synchronoustest.Load(t)
	db := memdb.New()
	fixture.WriteDatabase(t, prefixdb.New(chainDBPrefix, db))

	ctx, sut := newSUT(t,
		withDB(db),
		withGenesis(fixture.CoreGenesis(t)),
		withUpgrades(fixture.Upgrades),
		// The fixture was generated without pruning, which marked the database
		// to refuse later pruning runs.
		withArchival(),
	)
	sut.requireSynchronousRPCs(ctx, t, fixture.AllRPCCalls(), fixture.Blocks)
}

// TestBootstrappedSynchronousRPCs executes the synchronous history during
// bootstrapping and verifies that JSON-RPC responses are correct.
func TestBootstrappedSynchronousRPCs(t *testing.T) {
	fixture, opts, _ := synchronousFixture(t)
	tests := []struct {
		name  string
		opts  []sutOption
		calls []synchronoustest.RPCCall
	}{
		{
			name: "hashdb_archival",
			opts: []sutOption{withArchival()},
			// Archival hashdb nodes are the only nodes that are guaranteed to
			// support eth_getProof.
			calls: fixture.AllRPCCalls(),
		},
		{
			name:  "hashdb_pruning",
			calls: fixture.RPCCalls,
		},
		{
			name:  "hashdb_pruning_no_snapshot",
			opts:  []sutOption{withSnapshotDisabled()},
			calls: fixture.RPCCalls,
		},
		{
			name:  "firewood",
			opts:  []sutOption{withScheme(firewood.Scheme)},
			calls: fixture.RPCCalls,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, sut := newSUT(t, append(opts, tt.opts...)...)
			sut.acceptSynchronousBlocks(ctx, t, fixture.Blocks[1:])

			require.NoErrorf(t, sut.SetPreference(ctx, sut.LastAcceptedID(ctx, t), nil), "%T.SetPreference()", sut.VM)
			require.NoErrorf(t, sut.SetState(ctx, snow.NormalOp), "%T.SetState(NormalOp)", sut.VM)
			sut.requireSynchronousRPCs(ctx, t, tt.calls, fixture.Blocks)
		})
	}
}

// requireSynchronousRPCs replays calls, recorded from the synchronous VM, and
// requires an identical response. It also requires every block to be served
// identically by number and by hash.
func (s *SUT) requireSynchronousRPCs(
	ctx context.Context,
	t *testing.T,
	calls []synchronoustest.RPCCall,
	blocks []synchronoustest.Block,
) {
	t.Helper()

	for _, call := range calls {
		t.Run(call.Name, func(t *testing.T) {
			t.Parallel()

			var got json.RawMessage
			err := s.EthClient().CallContext(ctx, &got, call.Method, call.Args()...)
			if call.Error != "" {
				require.EqualErrorf(t, err, call.Error, "%s(%s)", call.Method, call.Params)
				return
			}
			require.NoErrorf(t, err, "%s(%s)", call.Method, call.Params)

			want := decodeRPCResult(t, call.Result)
			if diff := cmp.Diff(want, decodeRPCResult(t, got)); diff != "" {
				t.Errorf("%s(%s) response diff (-want +got):\n%s", call.Method, call.Params, diff)
			}
		})
	}

	// We test block lookups separately because SAE decided not to support
	// totalDifficulty and always report 0.
	//
	// TODO: Once libevm is updated to remove totalDifficulty, we can remove
	// this special case and test block lookups like any other RPC.
	opts := cmp.Options{
		cmputils.Blocks(),
		cmputils.Headers(),
		cmpopts.EquateEmpty(),
	}
	for _, block := range blocks {
		t.Run(fmt.Sprintf("block_%02d_%s", block.Number, block.Fork), func(t *testing.T) {
			t.Parallel()

			t.Logf("%s", block.Description)
			want := block.EthBlock(t)

			byNumber, err := s.EthClient().BlockByNumber(ctx, new(big.Int).SetUint64(block.Number))
			require.NoErrorf(t, err, "BlockByNumber(%d)", block.Number)
			if diff := cmp.Diff(want, byNumber, opts); diff != "" {
				t.Errorf("BlockByNumber(%d) diff (-want +got):\n%s", block.Number, diff)
			}

			byHash, err := s.EthClient().BlockByHash(ctx, block.Hash)
			require.NoErrorf(t, err, "BlockByHash(%s)", block.Hash)
			if diff := cmp.Diff(want, byHash, opts); diff != "" {
				t.Errorf("BlockByHash(%s) diff (-want +got):\n%s", block.Hash, diff)
			}
		})
	}
}

// decodeRPCResult decodes a JSON-RPC result into its generic Go representation,
// so that responses are compared by content rather than by encoding. Numbers
// are preserved as [json.Number] to avoid precision loss.
func decodeRPCResult(tb testing.TB, raw json.RawMessage) any {
	tb.Helper()

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	require.NoErrorf(tb, dec.Decode(&v), "decoding JSON-RPC result %s", raw)
	return v
}

// TestGetProofOddFirstByteStorageKey is a regression test for issue #6472:
// eth_getProof must return a valid EIP-1186 storage proof (matching the proven
// value against storageHash) for storage slots whose first byte is odd, not
// only those whose first byte is even.
func TestGetProofOddFirstByteStorageKey(t *testing.T) {
	w := saetest.NewUNSAFEWallet(t, 1, types.LatestSigner(saetest.ChainConfig()))

	oddSlot := common.Hash{0xbd, 0x3a, 0x73}
	evenSlot := common.Hash{0xd0, 0x88, 0x67}
	oddVal := big.NewInt(0x2a)
	evenVal := big.NewInt(0x2b)

	contract := common.Address{'c', 'o', 'd', 'e'}
	code := slices.Concat(
		saetest.Push(t, oddVal.Bytes()),
		saetest.Push(t, oddSlot[:]),
		saetest.Ops(vm.SSTORE),
		saetest.Push(t, evenVal.Bytes()),
		saetest.Push(t, evenSlot[:]),
		saetest.Ops(vm.SSTORE),
		saetest.Ops(vm.STOP),
	)

	ctx, sut := newSUT(t,
		withMaxAllocFor(w.Addresses()...),
		withAccount(contract, types.Account{Code: code}),
	)

	tx := w.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        &contract,
		Gas:       100_000,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(1),
	})
	require.NoErrorf(t, sut.EthClient().SendTransaction(ctx, tx), "%T.SendTransaction()", sut.EthClient())
	sut.WaitForPendingTxs(ctx, t, tx)

	blk := sut.RunConsensusLoop(ctx, t)
	require.Len(t, blk.Receipts(), 1, "block receipts")
	require.Equal(t, types.ReceiptStatusSuccessful, blk.Receipts()[0].Status, "tx status")
	require.NoError(t, blk.WaitUntilExecuted(ctx), "WaitUntilExecuted()")

	got, err := sut.EthClient().GetProof(ctx, contract, []string{oddSlot.Hex(), evenSlot.Hex()}, blk.Number())
	require.NoError(t, err, "GetProof()")
	require.NotNil(t, got, "GetProof() result")

	saetest.VerifyProof(t, blk.PostExecutionStateRoot(), got)
	require.Len(t, got.StorageProof, 2, "len(GetProof().StorageProof)")
	assert.Zerof(t, oddVal.Cmp(got.StorageProof[0].Value), "odd slot value: want %d, got %s", oddVal, got.StorageProof[0].Value)
	assert.Zerof(t, evenVal.Cmp(got.StorageProof[1].Value), "even slot value: want %d, got %s", evenVal, got.StorageProof[1].Value)
}
