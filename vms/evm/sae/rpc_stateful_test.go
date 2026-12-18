// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/arr4n/shed/testerr"
	"github.com/ava-labs/libevm/accounts/abi/bind"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/crypto"
	"github.com/ava-labs/libevm/eth/tracers"
	"github.com/ava-labs/libevm/eth/tracers/logger"
	"github.com/ava-labs/libevm/eth/tracers/native"
	"github.com/ava-labs/libevm/libevm/ethapi"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/ava-labs/libevm/params"
	"github.com/ava-labs/libevm/rpc"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/cmputils"
	"github.com/ava-labs/avalanchego/vms/evm/hook/hookstest"
	"github.com/ava-labs/avalanchego/vms/evm/saedb"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"
	"github.com/ava-labs/avalanchego/vms/evm/saetest/escrow"

	saeparams "github.com/ava-labs/avalanchego/vms/evm/params"
	saerpc "github.com/ava-labs/avalanchego/vms/evm/sae/rpc"
	ethereum "github.com/ava-labs/libevm"
)

// TestStateQueryOnNonCanonicalBlock verifies that state-dependent RPC calls
// (e.g. eth_getBalance) on a verified-but-not-accepted in-memory block return
// [blocks.ErrNonCanonicalBlock], while non-state lookups return nil (not found).
func TestStateQueryOnNonCanonicalBlock(t *testing.T) {
	ctx, sut := newSUT(t, 1)
	b := unwrap(t, sut.createAndVerifyBlock(t, sut.lastAcceptedBlock(t)))

	sut.testRPC(ctx, t, []rpcTest{
		{
			method:  "eth_getBalance",
			args:    []any{sut.wallet.Addresses()[0], rpc.BlockNumberOrHashWithHash(b.Hash(), false)},
			wantErr: testerr.Contains(blocks.ErrNonCanonicalBlock.Error()),
		},
		{
			method: "eth_getBlockByHash",
			args:   []any{b.Hash(), false},
			want:   (*types.Header)(nil),
		},
	}...)
}

// TestStateQueryBlocksUntilExecuted verifies that state-dependent RPC calls on
// an accepted-but-unexecuted block will wait until execution completes,
// regardless of whether the block is addressed by hash or height.
func TestStateQueryBlocksUntilExecuted(t *testing.T) {
	blockingPrecompile := common.Address{'b', 'l', 'o', 'c', 'k'}
	precompileOpt, unblock := withBlockingPrecompile(blockingPrecompile)
	ctx, sut := newSUT(t, 2, precompileOpt)
	defer unblock()

	addr := sut.wallet.Addresses()[1]
	want, err := sut.BalanceAt(ctx, addr, nil)
	require.NoError(t, err, "%T.BalanceAt(latest)", sut.Client)

	b := sut.runConsensusLoop(t, sut.wallet.SetNonceAndSign(t, 0, &types.LegacyTx{
		To:       &blockingPrecompile,
		Gas:      params.TxGas,
		GasPrice: big.NewInt(1),
	}))

	// Running in parallel allows the main test to unblock() after the tests are
	// started.
	sut.testRPC(ctx, t, []rpcTest{
		{
			method:   "eth_getBalance",
			args:     []any{addr, rpc.BlockNumberOrHashWithHash(b.Hash(), false)},
			want:     (*hexutil.Big)(want),
			parallel: true,
		},
		{
			method:   "eth_getBalance",
			args:     []any{addr, rpc.BlockNumberOrHashWithNumber(rpc.BlockNumber(b.Number().Int64()))},
			want:     (*hexutil.Big)(want),
			parallel: true,
		},
	}...)
}

// traceResult is [tracers.TxTraceResult] with a typed Result.
type traceResult[T any] struct {
	TxHash common.Hash `json:"txHash"`
	Result T           `json:"result"`
	Error  string      `json:"error"`
}

// writeRLPToFile writes the value's RLP encoding to a temporary file, returning
// both the encoding and the file path.
func writeRLPToFile(tb testing.TB, v any) (hexutil.Bytes, string) {
	tb.Helper()
	b := encodeRLP(tb, v)
	file := filepath.Join(tb.TempDir(), "value.rlp")
	require.NoError(tb, os.WriteFile(file, b, 0o600), "os.WriteFile()")
	return b, file
}

// logTopOfStackAfter returns code with a LOG1 of the top of the stack appended
// by [saetest.LogTopOfStackAfter], the program counter of that LOG1, and cmp
// options for comparing its trace result.
//
// The options ignore all other opcode results and ignore
// [logger.StructLogRes.Gas] and [logger.StructLogRes.GasCost].
func logTopOfStackAfter(tb testing.TB, code []byte) ([]byte, uint64, cmp.Options) {
	tb.Helper()
	codeWithLog := saetest.LogTopOfStackAfter(code)
	logPC := uint64(len(codeWithLog) - 2) //#nosec G115 -- LogTopOfStackAfter appends 4 bytes
	require.Equalf(tb, vm.LOG1, vm.OpCode(codeWithLog[logPC]), "Bad test setup; opcode at program counter %d", logPC)
	return codeWithLog, logPC, cmp.Options{
		cmpopts.IgnoreSliceElements(func(r logger.StructLogRes) bool {
			return r.Pc != logPC || r.Op != vm.LOG1.String()
		}),
		cmpopts.IgnoreFields(logger.StructLogRes{}, "Gas", "GasCost"),
	}
}

// startExecutingBlockResult describes the start-executing-block hook's inputs.
// The hashes commit to every field of the parent header and block it receives,
// so a faked or re-sealed one changes them. Balance counts the calls, which the
// hashes can't, as a hook applied twice records the same ones.
type startExecutingBlockResult struct {
	ParentHash common.Hash
	BlockHash  common.Hash
	Balance    *uint256.Int
}

func (r startExecutingBlockResult) Bytes() []byte {
	balance := r.Balance.Bytes32()
	return slices.Concat(
		r.ParentHash[:],
		r.BlockHash[:],
		balance[:],
	)
}

// Hex is the encoding of [startExecutingBlockResult.Bytes] that a caller sees
// in [logger.ExecutionResult.ReturnValue].
func (r startExecutingBlockResult) Hex() string {
	return common.Bytes2Hex(r.Bytes())
}

// withStartExecutingBlockPrecompile records each start-executing-block hook
// call in the precompile's own account, and registers a precompile returning
// the recorded [startExecutingBlockResult]. No debug_trace* endpoint exposes
// the hook, so returning its inputs as data is what makes them assertable.
func withStartExecutingBlockPrecompile(precompile common.Address) sutOption {
	var (
		parentHashSlot = common.Hash{0}
		blockHashSlot  = common.Hash{1}
	)
	precompileOpt := withPrecompile(precompile, vm.NewStatefulPrecompile(
		func(env vm.PrecompileEnvironment, _ []byte) ([]byte, error) {
			sdb := env.ReadOnlyState()
			result := startExecutingBlockResult{
				ParentHash: sdb.GetState(precompile, parentHashSlot),
				BlockHash:  sdb.GetState(precompile, blockHashSlot),
				Balance:    sdb.GetBalance(precompile),
			}
			return result.Bytes(), nil
		},
	))

	return options.Func[sutConfig](func(c *sutConfig) {
		precompileOpt.Configure(c)
		c.hooks.StartExecutingBlockFn = func(_ params.Rules, sdb *state.StateDB, parent *types.Header, b *types.Block) error {
			sdb.SetState(precompile, parentHashSlot, parent.Hash())
			sdb.SetState(precompile, blockHashSlot, b.Hash())
			// A non-empty account stops EIP-158 deleting the slots above, as
			// emptiness ignores storage. Also acts as a counter for the number
			// of times the hook is called.
			sdb.AddBalance(precompile, uint256.NewInt(1))
			return nil
		}
	})
}

// TestDebugTrace covers the debug namespace's tracing endpoints. Blocks execute
// after acceptance, so every endpoint replays against a faked header carrying
// post-execution results.
func TestDebugTrace(t *testing.T) {
	// A controlled clock keeps the executed base fees reproducible.
	timeOpt, clock := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	precompile := common.Address{'p', 'r', 'e', 'c', 'o', 'm', 'p'}
	ctx, sut := newSUT(t, 2,
		timeOpt,
		// Using an increased base fee allows the fee to change during the test.
		withGenesisBaseFee(params.GWei),
		withStartExecutingBlockPrecompile(precompile),
	)
	var (
		sender = sut.wallet.Addresses()[0]
		// Above the genesis base fee, which rises as the blocks below burn gas.
		gasPrice = big.NewInt(2 * params.GWei)
	)

	// Issuing two blocks with over-declared gas ensures that the parent's
	// worstcase and executed base fees differ.
	burnGas := func() *types.Transaction {
		return sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			GasFeeCap: gasPrice,
			Gas:       1e6,
		})
	}
	sut.runConsensusLoop(t, burnGas())
	parent := sut.runConsensusLoop(t, burnGas())
	// The parent block's base fees MUST differ to ensure we are asserting that
	// the correct value is used.
	require.NotZero(t, parent.EthBlock().BaseFee().Cmp(parent.ExecutedBaseFee().ToBig()), "Worst-case and executed base fees MUST differ")

	callPrecompile := func() *types.Transaction {
		return sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			GasFeeCap: gasPrice,
			Gas:       1e6,
			To:        &precompile,
		})
	}

	// Time passing between the parent and the traced block means the gas clock
	// MUST be fast-forwarded to the traced block's time to reach its base fee.
	clock.Advance(time.Second)

	// The traced block reports what its start-executing-block hook saw at index
	// 0 and logs the base fee it replayed with at index 1.
	precompileTx := callPrecompile()
	logBaseFeeCode, logBaseFeePC, cmpBaseFeeLOG1 := logTopOfStackAfter(t, saetest.Ops(vm.BASEFEE))
	baseFeeTx := sut.wallet.SetNonceAndSign(t, 1, &types.DynamicFeeTx{
		GasFeeCap: gasPrice,
		Gas:       1e6,
		Data:      logBaseFeeCode,
	})
	b := sut.runConsensusLoop(t, precompileTx, baseFeeTx)
	require.NotEqual(t, parent.BuildTime(), b.BuildTime(), "Parent and traced block build times MUST differ")

	require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
	require.Lenf(t, b.Transactions(), 2, "%T.Transactions()", b)

	baseFee := b.ExecutedBaseFee()
	// The block's base fees MUST differ to ensure we are asserting that the
	// correct value is used.
	require.NotZero(t, b.EthBlock().BaseFee().Cmp(baseFee.ToBig()), "Worst-case and executed base fees MUST differ")

	ethBlock := b.EthBlock()
	blockRLP, blockFile := writeRLPToFile(t, ethBlock)

	// Sibling was rejected in favor of b, but can still be traced.
	siblingHeader := ethBlock.Header()
	siblingHeader.Nonce = types.EncodeNonce(ethBlock.Nonce() + 1)
	sibling := ethBlock.WithSeal(siblingHeader)

	unacceptedTx := callPrecompile()
	unaccepted := unwrap(t, sut.buildAndParseBlock(t, sut.lastAcceptedBlock(t), unacceptedTx)).EthBlock()
	unacceptedRLP, unacceptedFile := writeRLPToFile(t, unaccepted)

	// precompileResult is what the precompile should return during the provided
	// block's execution.
	precompileResult := func(block *types.Block) startExecutingBlockResult {
		return startExecutingBlockResult{
			ParentHash: block.ParentHash(),
			BlockHash:  block.Hash(),
			Balance:    uint256.NewInt(block.NumberU64()),
		}
	}
	// wantPrecompileResults returns the results of tracing the block, whose
	// first transaction calls the precompile and whose others return nothing.
	wantPrecompileResults := func(block *types.Block) []traceResult[*logger.ExecutionResult] {
		txs := block.Transactions()
		results := make([]traceResult[*logger.ExecutionResult], len(txs))
		for i, tx := range txs {
			results[i] = traceResult[*logger.ExecutionResult]{
				TxHash: tx.Hash(),
				Result: new(logger.ExecutionResult),
			}
		}
		results[0].Result.ReturnValue = precompileResult(block).Hex()
		return results
	}
	wantTracedResults := wantPrecompileResults(ethBlock)
	callPrecompileArgs := ethapi.TransactionArgs{
		From: new(sender),
		To:   &precompile,
	}

	t.Run("before_block_hook", func(t *testing.T) {
		sut.testRPC(ctx, t, withCmpOpts(
			[]rpcTest{
				{
					method: "debug_traceBlockByNumber",
					args:   []any{hexutil.Uint64(ethBlock.NumberU64())},
					want:   wantTracedResults,
				},
				{
					name:   "latest_block",
					method: "debug_traceBlockByNumber",
					args:   []any{rpc.LatestBlockNumber},
					want:   wantTracedResults,
				},
				{
					method: "debug_traceBlockByHash",
					args:   []any{ethBlock.Hash()},
					want:   wantTracedResults,
				},
				{
					// Tracing by RLP MUST match tracing by number, so the fee the
					// block is re-sealed with cannot reach the hook.
					method: "debug_traceBlock",
					args:   []any{blockRLP},
					want:   wantTracedResults,
				},
				{
					method: "debug_traceBlockFromFile",
					args:   []any{blockFile},
					want:   wantTracedResults,
				},
				{
					method: "debug_traceTransaction",
					args:   []any{precompileTx.Hash()},
					want: logger.ExecutionResult{
						ReturnValue: precompileResult(ethBlock).Hex(),
					},
				},
				{
					// The supplied block reaches the hook, not the canonical
					// sibling at the same height.
					name:   "supplied_sibling_of_canonical",
					method: "debug_traceBlock",
					args:   []any{encodeRLP(t, sibling)},
					want:   wantPrecompileResults(sibling),
				},
				{
					name:   "supplied_unaccepted",
					method: "debug_traceBlock",
					args:   []any{unacceptedRLP},
					want:   wantPrecompileResults(unaccepted),
				},
				{
					name:   "supplied_unaccepted_from_file",
					method: "debug_traceBlockFromFile",
					args:   []any{unacceptedFile},
					want:   wantPrecompileResults(unaccepted),
				},
				{
					name:   "call_on_latest",
					method: "debug_traceCall",
					args:   []any{callPrecompileArgs, rpc.LatestBlockNumber},
					want: logger.ExecutionResult{
						ReturnValue: precompileResult(ethBlock).Hex(),
					},
				},
				{
					// debug_traceCall applies no start-executing-block changes, so
					// a result carrying the canonical child's would mean they
					// leaked in.
					name:   "call_on_parent",
					method: "debug_traceCall",
					args:   []any{callPrecompileArgs, rpc.BlockNumber(parent.NumberU64())}, // #nosec G115 -- block heights are small
					want: logger.ExecutionResult{
						ReturnValue: precompileResult(parent.EthBlock()).Hex(),
					},
				},
			},
			// Gas and structured logs are the base-fee subtest's concern.
			cmpopts.IgnoreFields(logger.ExecutionResult{}, "Gas", "StructLogs"),
		)...)
	})

	wantBaseFeeTxResult := logger.ExecutionResult{
		Gas: b.Receipts()[1].GasUsed,
		StructLogs: []logger.StructLogRes{{
			Pc:    logBaseFeePC,
			Op:    vm.LOG1.String(),
			Depth: 1,
			Stack: new([]string{
				baseFee.Hex(),
				"0x0", "0x0", // LOG1's size and offset
			}),
		}},
	}
	wantBaseFeeBlockResults := []traceResult[*logger.ExecutionResult]{
		{
			TxHash: precompileTx.Hash(),
			Result: &logger.ExecutionResult{
				Gas: b.Receipts()[0].GasUsed,
			},
		},
		{
			TxHash: baseFeeTx.Hash(),
			Result: &wantBaseFeeTxResult,
		},
	}

	t.Run("executed_base_fee", func(t *testing.T) {
		sut.testRPC(ctx, t, withCmpOpts(
			[]rpcTest{
				{
					method: "debug_traceBlockByNumber",
					args:   []any{hexutil.Uint64(ethBlock.NumberU64())},
					want:   wantBaseFeeBlockResults,
				},
				{
					name:   "latest_block",
					method: "debug_traceBlockByNumber",
					args:   []any{rpc.LatestBlockNumber},
					want:   wantBaseFeeBlockResults,
				},
				{
					method: "debug_traceBlockByHash",
					args:   []any{ethBlock.Hash()},
					want:   wantBaseFeeBlockResults,
				},
				{
					// The supplied header carries the worst-case bound, so the
					// executed fee in the result proves it was discarded.
					method: "debug_traceBlock",
					args:   []any{blockRLP},
					want:   wantBaseFeeBlockResults,
				},
				{
					method: "debug_traceBlockFromFile",
					args:   []any{blockFile},
					want:   wantBaseFeeBlockResults,
				},
				{
					method: "debug_traceTransaction",
					args:   []any{baseFeeTx.Hash()},
					want:   wantBaseFeeTxResult,
				},
				{
					name:   "call_on_latest",
					method: "debug_traceCall",
					args: []any{
						ethapi.TransactionArgs{
							From: new(sender),
							Data: new(hexutil.Bytes(logBaseFeeCode)),
							// Traced calls set [vm.Config.NoBaseFee], which
							// zeroes the base fee unless we pay a gas price.
							GasPrice: (*hexutil.Big)(gasPrice),
						},
						rpc.LatestBlockNumber,
					},
					want: logger.ExecutionResult{
						StructLogs: wantBaseFeeTxResult.StructLogs,
					},
					// A call consumes different gas to the transaction above.
					extraCmpOpts: cmp.Options{
						cmpopts.IgnoreFields(logger.ExecutionResult{}, "Gas"),
					},
				},
			},
			cmpBaseFeeLOG1,
			// Return values belong to the hook subtest, and the precompile's
			// transaction has no structured logs to compare.
			cmpopts.IgnoreFields(logger.ExecutionResult{}, "ReturnValue"),
			cmpopts.EquateEmpty(),
		)...)
	})

	// wantBlockHash returns the results of tracing the block, ech frame should
	// report the block's own hash.
	wantBlockHash := func(block *types.Block) []traceResult[[]native.FlatCallFrame] {
		hash := block.Hash()
		txs := block.Transactions()
		results := make([]traceResult[[]native.FlatCallFrame], len(txs))
		for i, tx := range txs {
			results[i] = traceResult[[]native.FlatCallFrame]{
				TxHash: tx.Hash(),
				Result: []native.FlatCallFrame{
					{BlockHash: &hash},
				},
			}
		}
		return results
	}
	flatCallTracer := tracers.TraceConfig{
		Tracer: new("flatCallTracer"),
	}

	t.Run("reported_block_hash", func(t *testing.T) {
		sut.testRPC(ctx, t, withCmpOpts(
			[]rpcTest{
				{
					name:   "canonical_by_hash",
					method: "debug_traceBlockByHash",
					args:   []any{ethBlock.Hash(), flatCallTracer},
					want:   wantBlockHash(ethBlock),
				},
				{
					name:   "canonical_by_number",
					method: "debug_traceBlockByNumber",
					args:   []any{hexutil.Uint64(ethBlock.NumberU64()), flatCallTracer},
					want:   wantBlockHash(ethBlock),
				},
				{
					name:   "supplied_sibling_of_canonical",
					method: "debug_traceBlock",
					args:   []any{encodeRLP(t, sibling), flatCallTracer},
					want:   wantBlockHash(sibling),
				},
				{
					name:   "supplied_unaccepted",
					method: "debug_traceBlock",
					args:   []any{unacceptedRLP, flatCallTracer},
					want:   wantBlockHash(unaccepted),
				},
				{
					name:   "supplied_unaccepted_from_file",
					method: "debug_traceBlockFromFile",
					args:   []any{unacceptedFile, flatCallTracer},
					want:   wantBlockHash(unaccepted),
				},
			},
			cmp.Transformer("onlyBlockHash", func(f native.FlatCallFrame) *common.Hash {
				return f.BlockHash
			}),
		)...)
	})

	// TODO(StephenButtolph): convert these to e2e tests, which exercise the
	// built binary. This file imports the native tracer package for its own
	// types, so it registers "callTracer" itself and would pass were the rpc
	// package's force-load deleted. Nothing here imports the JavaScript
	// evaluator, so that row does depend on the force-load, but is fragile.
	t.Run("named_tracers", func(t *testing.T) {
		sut.testRPC(ctx, t, []rpcTest{
			{
				name:   "call_tracer",
				method: "debug_traceTransaction",
				args: []any{precompileTx.Hash(), tracers.TraceConfig{
					Tracer: new("callTracer"),
				}},
				want: native.CallFrame{
					From:    sender,
					To:      &precompile,
					Gas:     precompileTx.Gas(),
					GasUsed: b.Receipts()[0].GasUsed,
					Value:   big.NewInt(0),
				},
				extraCmpOpts: cmp.Options{
					cmputils.BigInts(),
					// Output belongs to the hook subtest.
					cmpopts.IgnoreFields(native.CallFrame{}, "Output"),
				},
			},
			{
				name:   "javascript",
				method: "debug_traceTransaction",
				args: []any{precompileTx.Hash(), tracers.TraceConfig{
					Tracer: new(`{
						fault: function() {},
						result: function() { return "ok" }
					}`),
				}},
				want: "ok",
			},
		}...)
	})
}

// readStructLogsFromFile decodes the file's stream of JSON-encoded
// [logger.StructLog] values.
func readStructLogsFromFile(tb testing.TB, file string) []logger.StructLog {
	tb.Helper()

	trace, err := os.ReadFile(file) //#nosec G304 -- The path comes from the test itself, not from user input.
	require.NoErrorf(tb, err, "os.ReadFile(%q)", file)

	// Every line describes one executed opcode, bar the last, which summarises
	// the execution and therefore decodes as a zero [logger.StructLog].
	var steps []logger.StructLog
	dec := json.NewDecoder(bytes.NewReader(trace))
	for dec.More() {
		var step logger.StructLog
		require.NoError(tb, dec.Decode(&step), "decoding trace line")
		steps = append(steps, step)
	}
	return steps
}

// TestDebugStandardTraceBlockToFile verifies the per-transaction structured-log
// files, named with the caller-named block's hash rather than the faked
// header's.
//
// This function returns random output and produces files as a side-effect, so
// [SUT.testRPC]'s comparison can't be used.
func TestDebugStandardTraceBlockToFile(t *testing.T) {
	ctx, sut := newSUT(t, 1)

	code, logPC, onlyLOG1 := logTopOfStackAfter(t, saetest.Ops(vm.NUMBER))
	tx := sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		Gas:       1e6,
		GasFeeCap: big.NewInt(params.GWei),
		Data:      code,
	})
	b := sut.runConsensusLoop(t, tx)

	var files []string
	require.NoError(t, sut.CallContext(ctx, &files, "debug_standardTraceBlockToFile", b.Hash()), "CallContext(debug_standardTraceBlockToFile)")
	t.Cleanup(func() {
		for _, file := range files {
			assert.NoErrorf(t, os.Remove(file), "os.Remove(trace file: %q)", file)
		}
	})

	require.Len(t, files, 1, "one trace file per transaction")
	file := files[0]

	// Blocks served for tracing carry faked headers, so the name demonstrates
	// that the real hash was reported instead of the faked hash own.
	hashInFileName := fmt.Sprintf("%#x", b.Hash().Bytes()[:4])
	assert.Containsf(t, file, hashInFileName, "file name returned by debug_standardTraceBlockToFile MUST contain the canonical hash of block %#x", b.Hash())

	// The contract LOG1s the block number, so this log only appears if the file
	// really does trace the execution in the block that executed it.
	want := []logger.StructLogRes{{
		Pc:    logPC,
		Op:    vm.LOG1.String(),
		Depth: 1,
		Stack: new([]string{
			uint256.NewInt(b.NumberU64()).Hex(),
			"0x0", "0x0", // LOG1's size and offset
		}),
	}}
	got := logger.FormatLogs(readStructLogsFromFile(t, file))
	if diff := cmp.Diff(want, got, onlyLOG1); diff != "" {
		t.Errorf("Structured logs in file written by debug_standardTraceBlockToFile diff (-want +got):\n%s", diff)
	}
}

// TestDebugIntermediateRoots verifies that debug_intermediateRoots returns one
// root per transaction, the last of which is the block's post-execution root.
func TestDebugIntermediateRoots(t *testing.T) {
	const commitInterval = 4

	tests := []struct {
		name string
		opts []sutOption
	}{
		{
			name: "hashdb_archival",
			opts: []sutOption{withArchival()},
		},
		{
			name: "hashdb_pruning",
			opts: []sutOption{withCommitInterval(commitInterval)},
		},
		{
			name: "firewood_archival_every",
			opts: []sutOption{withFirewood(), withArchival(), withCommitInterval(1)},
		},
		{
			name: "firewood_archival_interval",
			opts: []sutOption{withFirewood(), withArchival(), withCommitInterval(commitInterval)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const (
				numBlocks   = 2*commitInterval + 3
				txsPerBlock = 2
			)

			srcDB := memdb.New()
			xdb := saetest.NewHeightIndexDB()
			timeOpt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
			dataDir := t.TempDir()
			opts := append(slices.Clone(tt.opts), options.Func[sutConfig](func(c *sutConfig) {
				c.dataDir = dataDir
			}))
			ctx, src := newSUT(t, txsPerBlock, append(slices.Clone(opts), withDB(srcDB), withExecResultsDB(xdb), timeOpt)...)

			blks := make([]*blocks.Block, 0, numBlocks)
			for range numBlocks {
				vmTime.AdvanceToSettle(ctx, t, src.lastAcceptedBlock(t))
				txs := make([]*types.Transaction, txsPerBlock)
				for i := range txs {
					txs[i] = src.wallet.SetNonceAndSign(t, i, &types.LegacyTx{
						To:       &common.Address{},
						Gas:      params.TxGas,
						GasPrice: big.NewInt(1),
						Value:    big.NewInt(1),
					})
				}
				block := src.runConsensusLoop(t, txs...)
				require.Lenf(t, block.Transactions(), len(txs), "%T.Transactions()", block)
				blks = append(blks, block)
			}

			// restarting the VM clears the cache
			src.close()
			ctx, sut := newSUT(t, txsPerBlock, append(slices.Clone(opts),
				withDB(saetest.CopyDB(t, srcDB)),
				withExecResultsDB(xdb.Clone()),
			)...)

			for _, block := range blks {
				t.Run(fmt.Sprintf("block_%d", block.NumberU64()), func(t *testing.T) {
					var roots []common.Hash
					require.NoError(t, sut.CallContext(ctx, &roots, "debug_intermediateRoots", block.Hash()), "CallContext(debug_intermediateRoots)")

					require.Len(t, roots, txsPerBlock, "one root per transaction")
					assert.NotEqual(t, roots[0], roots[1], "each transfer changes state (nonce and balances)")
					// This holds only because nothing modifies state after the last tx:
					// hookstest.Stub.FinishExecutingBlock is a no-op and there are no
					// end-of-block ops. Hooks that mutate post-transaction state (e.g.
					// the C-Chain's) would break this!!
					assert.Equal(t, block.PostExecutionStateRoot(), roots[txsPerBlock-1], "last root is the block's post-execution root")
				})
			}
		})
	}
}

func TestStatefulRPCs(t *testing.T) {
	opt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	ctx, sut := newSUT(t, 1, opt)

	escrowAddr := sut.deployEscrow(t)

	const escrowDepositVal = 42
	recipient := common.Address{'r', 'e', 'c', 'v'}
	b := sut.depositToEscrow(t, escrowAddr, recipient, big.NewInt(escrowDepositVal))
	callMsg := ethereum.CallMsg{
		From: sut.wallet.Addresses()[0],
		To:   &escrowAddr,
		Data: escrow.CallDataForBalance(recipient),
	}

	vmTime.AdvanceToSettle(ctx, t, b)
	for range 2 {
		bb := sut.runConsensusLoop(t)
		vmTime.AdvanceToSettle(ctx, t, bb)
	}
	_, ok := sut.rawVM.consensusCritical.Load(b.Hash())
	require.Falsef(t, ok, "%T[%#x] still in VM memory", b, b.Hash())

	storageKey := escrow.StorageKeyForBalance(recipient)
	storageKeyHex := storageKey.Hex()

	wantStorageValue := big.NewInt(escrowDepositVal)
	wantStorageBytes := uint256.NewInt(escrowDepositVal).PaddedBytes(32)

	tests := []struct {
		name string
		num  rpc.BlockNumber
	}{
		{
			name: "block_in_memory",
			num:  rpc.LatestBlockNumber,
		},
		{
			name: "block_on_disk",
			num:  rpc.BlockNumber(b.Number().Int64()),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			blockNum := big.NewInt(int64(tt.num))

			t.Run("eth_call", func(t *testing.T) {
				got, err := sut.CallContract(ctx, callMsg, blockNum)
				require.NoError(t, err, "CallContract()")
				assert.Equal(t, wantStorageBytes, got, "CallContract() result")
			})

			t.Run("eth_getBalance", func(t *testing.T) {
				got, err := sut.BalanceAt(ctx, escrowAddr, blockNum)
				require.NoError(t, err, "BalanceAt()")
				require.Zero(t, wantStorageValue.Cmp(got), "BalanceAt(): want %d, got %s", wantStorageValue, got)
			})

			t.Run("eth_getCode", func(t *testing.T) {
				got, err := sut.CodeAt(ctx, escrowAddr, blockNum)
				require.NoError(t, err, "CodeAt()")
				assert.Equal(t, escrow.ByteCode(), got, "CodeAt() result")
			})

			t.Run("eth_getStorageAt", func(t *testing.T) {
				got, err := sut.StorageAt(ctx, escrowAddr, storageKey, blockNum)
				require.NoError(t, err, "StorageAt()")
				assert.Equal(t, wantStorageBytes, got, "StorageAt() result")
			})

			t.Run("eth_getProof", func(t *testing.T) {
				got, err := sut.GetProof(ctx, escrowAddr, []string{storageKeyHex}, blockNum)
				require.NoError(t, err, "GetProof()")
				require.NotNil(t, got, "GetProof() result")

				saetest.VerifyProof(t, b.PostExecutionStateRoot(), got)
				assert.Equal(t, escrowAddr, got.Address, "GetProof().Address")
				assert.Zerof(t, wantStorageValue.Cmp(got.Balance), "GetProof().Balance: want %d, got %s", wantStorageValue, got.Balance)
				assert.Equal(t, crypto.Keccak256Hash(escrow.ByteCode()), got.CodeHash, "GetProof().CodeHash")
				assert.Equal(t, uint64(1), got.Nonce, "GetProof().Nonce")

				require.Len(t, got.StorageProof, 1, "len(GetProof().StorageProof)")
				storage := got.StorageProof[0]
				assert.Equal(t, storageKeyHex, storage.Key, "GetProof().StorageProof[0].Key")
				assert.Zerof(t, wantStorageValue.Cmp(storage.Value), "GetProof().StorageProof[0].Value: want %d, got %s", wantStorageValue, storage.Value)
			})
		})
	}
}

// TestStatefulRPCsEveryHeight tests the stateful RPCs are available for all
// block heights on multiple database configurations.
func TestStatefulRPCsEveryHeight(t *testing.T) {
	t.Parallel()

	const (
		commitInterval = 4
		// Spans two commit boundaries, heights between them, and a tail of
		// blocks that are not yet settled.
		numBlocks = 2*commitInterval + 3
	)

	tests := []struct {
		name string
		opts []sutOption
	}{
		{
			name: "hash_archival",
			opts: []sutOption{withArchival(), withCommitInterval(saedb.DefaultCommitInterval)},
		},
		{
			name: "hash_commit_every_block",
			opts: []sutOption{withCommitInterval(1)},
		},
		{
			name: "firewood_archival",
			opts: []sutOption{withFirewood(), withArchival(), withCommitInterval(saedb.DefaultCommitInterval)},
		},
		{
			name: "firewood_commit_every_block",
			opts: []sutOption{withFirewood(), withArchival(), withCommitInterval(1)},
		},
		{
			name: "firewood_commit_interval",
			opts: []sutOption{withFirewood(), withArchival(), withCommitInterval(commitInterval)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srcDB := memdb.New()
			srcHDB := saetest.NewHeightIndexDB()
			dataDir := t.TempDir()
			timeOpt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
			dbOpts := append(slices.Clone(tt.opts),
				timeOpt,
				options.Func[sutConfig](func(c *sutConfig) {
					c.dataDir = dataDir
					c.logLevel = logging.Warn
				}),
			)

			ctx, src := newSUT(t, 1, append(slices.Clone(dbOpts),
				withExecResultsDB(srcHDB),
				withDB(srcDB),
			)...)

			txHashes := make([]common.Hash, 0, numBlocks)
			prev := src.lastAcceptedBlock(t)
			for range numBlocks {
				// Settling the parent before building the next block evicts all
				// but the most recent blocks from memory.
				vmTime.AdvanceToSettle(ctx, t, prev)
				tx := src.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
					To:        &zeroAddr,
					Gas:       params.TxGas,
					GasFeeCap: big.NewInt(params.GWei),
				})
				b := src.runConsensusLoop(t, tx)
				require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
				txHashes = append(txHashes, tx.Hash())
				prev = b
			}

			sender := src.wallet.Addresses()[0]

			// restarting the VM clears all caches
			src.close()
			ctx, sut := newSUT(t, 1, append(slices.Clone(dbOpts),
				withExecResultsDB(srcHDB.Clone()),
				withDB(saetest.CopyDB(t, srcDB)),
			)...)

			// A plain transfer consumes exactly the intrinsic gas.
			wantTransferTrace := logger.ExecutionResult{
				Gas:        params.TxGas,
				StructLogs: []logger.StructLogRes{},
			}

			for height := range uint64(numBlocks) + 1 {
				t.Run(fmt.Sprintf("block_%02d", height), func(t *testing.T) {
					// checks `StateAtBlock`
					got, err := sut.NonceAt(ctx, sender, new(big.Int).SetUint64(height))
					require.NoError(t, err, "NonceAt()")
					assert.Equal(t, height, got, "NonceAt(): one transaction per block")

					// Can't trace genesis
					if height > 0 {
						// Checks `StateAtTransaction`
						sut.testRPC(ctx, t, rpcTest{
							method: "debug_traceTransaction",
							args:   []any{txHashes[height-1]},
							want:   wantTransferTrace,
						})
					}
				})
			}
		})
	}
}

// TestStatefulRPCsLatestOnly tests stateful RPC methods that don't accept a
// block number parameter via ethclient/gethclient and so always run against
// the latest block: eth_estimateGas and eth_createAccessList.
func TestStatefulRPCsLatestOnly(t *testing.T) {
	ctx, sut := newSUT(t, 1)

	escrowAddr := sut.deployEscrow(t)

	recipient := common.Address{'r', 'e', 'c', 'v'}
	callMsg := ethereum.CallMsg{
		From: sut.wallet.Addresses()[0],
		To:   &escrowAddr,
		Data: escrow.CallDataForBalance(recipient),
	}
	requireCallSucceedsWithGas := func(t *testing.T, msg ethereum.CallMsg, gas uint64) {
		t.Helper()

		msg.Gas = gas
		_, err := sut.CallContract(ctx, msg, nil)
		require.NoErrorf(t, err, "CallContract() with gas %d", gas)
	}

	t.Run("eth_estimateGas", func(t *testing.T) {
		gas, err := sut.EstimateGas(ctx, callMsg)
		require.NoError(t, err, "EstimateGas()")
		requireCallSucceedsWithGas(t, callMsg, gas)
	})

	t.Run("eth_createAccessList", func(t *testing.T) {
		accessList, gas, errMsg, err := sut.CreateAccessList(ctx, callMsg)
		require.NoError(t, err, "CreateAccessList()")
		require.Empty(t, errMsg, "CreateAccessList() error message")

		wantAccessList := &types.AccessList{{
			Address:     escrowAddr,
			StorageKeys: []common.Hash{escrow.StorageKeyForBalance(recipient)},
		}}
		require.Equal(t, wantAccessList, accessList, "CreateAccessList() access list")

		msg := callMsg
		msg.AccessList = *accessList
		requireCallSucceedsWithGas(t, msg, gas)
	})
}

// TestRevertError tests that eth_call and eth_estimateGas report a revert with
// the revert error code and the revert data, even if there is no revert data.
func TestRevertError(t *testing.T) {
	echoReverter := common.Address{'e', 'c', 'h', 'o'}
	ctx, sut := newSUT(t, 1, options.Func[sutConfig](func(c *sutConfig) {
		c.genesis.Alloc[echoReverter] = types.Account{
			// Reverts with its calldata as the revert data.
			Code: saetest.Ops(
				vm.CALLDATASIZE, vm.PUSH0, vm.PUSH0, vm.CALLDATACOPY, // https://www.evm.codes/#37
				vm.CALLDATASIZE, vm.PUSH0, vm.REVERT,
			),
			Balance: new(big.Int),
		}
	}))

	// revertErrCode is the JSON-RPC error code for execution reverts, matching the
	// value returned by [ethapi.RevertError.ErrorCode].
	const revertErrCode = 3

	type revertError interface {
		rpc.Error
		rpc.DataError
	}

	tests := []struct {
		name     string
		calldata hexutil.Bytes
		wantData string
	}{
		{
			name:     "without_data",
			calldata: nil,
			wantData: "0x",
		},
		{
			name:     "with_data",
			calldata: hexutil.Bytes{42},
			wantData: "0x2a",
		},
	}

	for _, method := range []string{"eth_call", "eth_estimateGas"} {
		for _, tt := range tests {
			t.Run(method+"/"+tt.name, func(t *testing.T) {
				args := ethapi.TransactionArgs{
					To:   &echoReverter,
					Data: &tt.calldata,
				}
				err := sut.CallContext(ctx, new(json.RawMessage), method, args)

				var got revertError
				require.ErrorAsf(t, err, &got, "%T.CallContext(%q)", sut, method)
				require.Equalf(t, revertErrCode, got.ErrorCode(), "%s error code", method)
				require.Equalf(t, vm.ErrExecutionReverted.Error(), got.Error(), "%s error message", method)
				require.Equalf(t, tt.wantData, got.ErrorData(), "%s error data", method)
			})
		}
	}
}

// TestSizeMinimumGas tests that gas limits recommended by RPCs satisfy the
// mempool's size-based minimum, even when execution uses less gas.
func TestSizeMinimumGas(t *testing.T) {
	ctx, sut := newSUT(t, 1)

	// Execution uses ~54k gas but the mempool requires ~420k because of the
	// tx size.
	msg := ethereum.CallMsg{
		From:      sut.wallet.Addresses()[0],
		To:        &common.Address{},
		GasFeeCap: big.NewInt(2 * params.GWei),
		GasTipCap: big.NewInt(1),
		Data:      make([]byte, 8192),
	}
	// send signs msg with the recommended gas and access list, and requires the
	// mempool to accept it. It returns msg with a gas allowance just below the
	// mempool's minimum for the signed tx.
	send := func(t *testing.T, gas uint64, accessList types.AccessList) ethereum.CallMsg {
		t.Helper()
		tx := sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:         msg.To,
			GasFeeCap:  msg.GasFeeCap,
			GasTipCap:  msg.GasTipCap,
			Data:       msg.Data,
			Gas:        gas,
			AccessList: accessList,
		})
		sut.mustSendTx(t, tx)

		below := msg
		below.Gas = sut.rawVM.mempool.MinGasForSize(tx.Size()) - 1
		return below
	}
	const errBelow = "exceeds allowance"

	t.Run("eth_estimateGas", func(t *testing.T) {
		gas, err := sut.EstimateGas(ctx, msg)
		require.NoError(t, err, "EstimateGas()")
		below := send(t, gas, nil)

		_, err = sut.EstimateGas(ctx, below)
		require.ErrorContains(t, err, errBelow, "EstimateGas() with gas %d", below.Gas) //nolint:forbidigo // RPC error
	})

	t.Run("eth_createAccessList", func(t *testing.T) {
		accessList, gas, vmErr, err := sut.CreateAccessList(ctx, msg)
		require.NoError(t, err, "CreateAccessList()")
		require.Empty(t, vmErr, "CreateAccessList() execution error")
		below := send(t, gas, *accessList)

		_, _, _, err = sut.CreateAccessList(ctx, below)
		require.ErrorContains(t, err, errBelow, "CreateAccessList() with gas %d", below.Gas) //nolint:forbidigo // RPC error
	})
}

func TestContractBindingsWhenPendingResolvesToLastExecuted(t *testing.T) {
	blocking := common.Address{'b', 'l', 'o', 'c', 'k'}
	opt, unblock := withBlockingPrecompile(blocking)
	defer unblock()

	ctx, sut := newSUT(
		t, 3, opt,
		options.Func[sutConfig](func(c *sutConfig) {
			// The [bind] package makes extensive use of [rpc.PendingBlockNumber],
			// which breaks when resolved as the last-accepted block.
			c.vmConfig.RPCConfig.ResolvePendingToLastExecuted = true
		}),
	)

	chainID, err := sut.ChainID(ctx)
	require.NoErrorf(t, err, "%T.ChainID()", sut.Client)
	opts, err := bind.NewKeyedTransactorWithChainID(sut.wallet.PrivateKey(0), chainID)
	require.NoError(t, err, "bind.NewKeyedTransactorWithChainID(...)")

	addr := sut.deployEscrow(t)
	contract := bind.NewBoundContract(addr, escrow.ABI(t), sut.Client, sut.Client, sut.Client)

	deposit := uint256.NewInt(42)
	recipient := sut.wallet.Addresses()[1]
	opts.Value = deposit.ToBig()
	tx, err := contract.Transact(opts, "deposit", recipient)
	require.NoErrorf(t, err, "%T.Transact(..., %q, %v)", contract, "deposit", recipient)

	sut.waitUntilTxsPending(t, tx)
	b := sut.runConsensusLoop(t)

	// No need to wait until executed! #LiveReceipts

	sut.testRPC(ctx, t, rpcTest{
		method: "eth_getTransactionReceipt",
		args:   []any{tx.Hash()},
		want: &types.Receipt{
			Type:        tx.Type(),
			Status:      types.ReceiptStatusSuccessful,
			BlockHash:   b.Hash(),
			BlockNumber: b.Number(),
			TxHash:      tx.Hash(),
			Logs: []*types.Log{escrow.WithDepositTopicsAndData(
				&types.Log{
					Address:     addr,
					BlockNumber: b.NumberU64(),
					BlockHash:   b.Hash(),
					TxHash:      tx.Hash(),
				},
				recipient,
				deposit,
			)},
		},
		extraCmpOpts: []cmp.Option{
			cmpopts.IgnoreFields(
				types.Receipt{},
				"Bloom",
				"EffectiveGasPrice",
				"CumulativeGasUsed",
				"GasUsed",
			),
		},
	})

	t.Run("pending_resolves_to_last_executed", func(t *testing.T) {
		sut.runConsensusLoop(t, sut.wallet.SetNonceAndSign(t, 2, &types.LegacyTx{
			// The blocking precompile stops this transaction from completing,
			// ensuring that the block doesn't become the last-executed. It
			// does, however, increment the last-accepted block thus ensuring
			// that the test doesn't pass erroneously by having
			// accepted==executed.
			To:       &blocking,
			GasPrice: big.NewInt(1),
			Gas:      1e6,
		}))

		// Although we don't have to wait for execution when testing receipts
		// above, there is a tiny chance that the block's execution is still
		// finishing up, which would cause the next assertion to see the
		// previous block.
		require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
		sut.testRPC(ctx, t, rpcTest{
			method: "eth_getHeaderByNumber",
			args:   []any{rpc.PendingBlockNumber},
			want:   b.Header(),
		})
	})
}

// TestTraceBlockMalformedHeaderForTxs is a regression test demonstrating a
// previous vulnerability in which a user-provided block could crash an RPC node
// due to nil-pointer dereferencing of regular and/or blob base fees. When used
// with a JS tracer, which spawns worker goroutines, the panic would not be
// recovered by the RPC's HTTP handler.
func TestTraceBlockMalformedHeaderForTxs(t *testing.T) {
	ctx, sut := newSUT(t, 1)

	async := unwrap(t, sut.buildAndParseBlock(t, sut.genesis)).Header()
	async.BaseFee = nil
	sync := types.CopyHeader(async)
	hookstest.ConvertToSynchronous(sync)
	syncWithBaseFee := types.CopyHeader(sync)
	syncWithBaseFee.BaseFee = big.NewInt(0)

	dynTx := &types.DynamicFeeTx{
		To:        &common.Address{},
		Gas:       params.TxGas,
		GasFeeCap: big.NewInt(1), // original attack vector
	}
	callBlobBaseFeeOp := &types.DynamicFeeTx{
		To:        nil, // runs data as code
		Gas:       1e6,
		GasFeeCap: big.NewInt(1),
		Data:      []byte{byte(vm.BLOBBASEFEE)},
	}
	blobTx := &types.BlobTx{}

	tests := []struct {
		name    string
		header  *types.Header
		tx      types.TxData
		wantErr testerr.Want
	}{
		{
			name:    "async_nil_base_fee",
			header:  async,
			tx:      dynTx,
			wantErr: nil, // async base fee is populated from the gas clock
		},
		{
			name:    "sync_nil_base_fee",
			header:  sync,
			tx:      dynTx,
			wantErr: testerr.Contains(saerpc.ErrMissingBaseFee.Error()),
		},
		{
			name:    "async_nil_blob_gas",
			header:  async,
			tx:      callBlobBaseFeeOp,
			wantErr: nil,
		},
		{
			name:    "sync_nil_blob_gas",
			header:  syncWithBaseFee,
			tx:      callBlobBaseFeeOp,
			wantErr: nil,
		},
		{
			name:    "async_with_blob_tx",
			header:  async,
			tx:      blobTx,
			wantErr: testerr.Contains(saerpc.ErrTxTypeUnsupported.Error()),
		},
		{
			name:    "sync_with_blob_tx",
			header:  sync,
			tx:      blobTx,
			wantErr: testerr.Contains(saerpc.ErrTxTypeUnsupported.Error()),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vector := encodeRLP(t, types.NewBlock(
				tt.header,
				types.Transactions{sut.wallet.SetNonceAndSign(t, 0, tt.tx)},
				nil,
				nil,
				saetest.TrieHasher(),
			))
			sut.wallet.DecrementNonce(t, 0)

			// Results of non-erroring traces are tested elsewhere.
			ignoreResults := cmp.Comparer(func(_, _ json.RawMessage) bool { return true })

			sut.testRPC(ctx, t, withCmpOpts(
				[]rpcTest{
					{
						name:    "default_tracer",
						method:  "debug_traceBlock",
						args:    []any{vector},
						want:    json.RawMessage{},
						wantErr: tt.wantErr,
					},
					{
						name:   "js_tracer",
						method: "debug_traceBlock",
						args: []any{
							vector,
							tracers.TraceConfig{Tracer: new("opcountTracer")}, // arbitrary JS tracer
						},
						want:    json.RawMessage{},
						wantErr: tt.wantErr,
					},
				},
				ignoreResults,
			)...)
		})
	}
}
