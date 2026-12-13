package paralleltest

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/ava-labs/avalanchego/vms/evm/precompile/parallel/evmcall"
	"github.com/ava-labs/libevm/accounts/abi"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/consensus"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/crypto"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/vms/evm/cmputils"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"
)

type evmcallTestChainContext struct{}

func (evmcallTestChainContext) GetHeader(common.Hash, uint64) *types.Header {
	return nil
}

func (evmcallTestChainContext) Engine() consensus.Engine {
	return evmcallTestEngine{}
}

type evmcallTestEngine struct {
	consensus.Engine
}

func (evmcallTestEngine) Author(header *types.Header) (common.Address, error) {
	return header.Coinbase, nil
}

func getResultInput(t *testing.T, index uint64) []byte {
	t.Helper()

	uint64Type, err := abi.NewType("uint64", "", nil)
	require.NoErrorf(t, err, "abi.NewType(%q, %q, nil) for getResult argument", "uint64", "")

	arguments, err := (abi.Arguments{{Type: uint64Type}}).Pack(index)
	require.NoErrorf(t, err, "ABI-pack getResult argument for request index %d", index)

	selector := crypto.Keccak256([]byte("getResult(uint64)"))[:4]
	input := make([]byte, 0, len(selector)+len(arguments))
	input = append(input, selector...)
	input = append(input, arguments...)
	return input
}

func abiEncodeBytesForTest(t *testing.T, value []byte) []byte {
	t.Helper()

	bytesType, err := abi.NewType("bytes", "", nil)
	require.NoErrorf(t, err, "abi.NewType(%q, %q, nil)", "bytes", "") // see https://google.github.io/styleguide/go/decisions.html re useful test cases, and identifying the function +/- inputs

	encoded, err := (abi.Arguments{{Type: bytesType}}).Pack(value)
	require.NoErrorf(t, err, "ABI-pack return bytes value of length %d", len(value))
	return encoded
}

func abiEncodeTargetRevertForTest(t *testing.T, index uint64, revertData []byte) []byte {
	t.Helper()

	uint64Type, err := abi.NewType("uint64", "", nil)
	require.NoErrorf(t, err, "abi.NewType(%q, %q, nil) for TargetCallReverted request index", "uint64", "")
	bytesType, err := abi.NewType("bytes", "", nil)
	require.NoErrorf(t, err, "abi.NewType(%q, %q, nil) for TargetCallReverted revert data", "bytes", "")

	arguments, err := (abi.Arguments{
		{Type: uint64Type},
		{Type: bytesType},
	}).Pack(index, revertData)
	require.NoErrorf(t, err, "ABI-pack TargetCallReverted for request index %d and revert-data length %d",
		index, len(revertData))

	selector := crypto.Keccak256([]byte("TargetCallReverted(uint64,bytes)"))[:4]
	return append(append([]byte(nil), selector...), arguments...)
}

func TestEVMHandler_PrecompileResults(t *testing.T) {
	handlerAddr := common.Address{'h', 'a', 'n', 'd', 'l', 'e', 'r'}
	intermediaryAddr := common.Address{'r', 'e', 'a', 'd', 'e', 'r'}
	targetAddr := common.Address{'t', 'a', 'r', 'g', 'e', 't'}
	unauthorizedAddr := common.Address{'n', 'o', 't', '-', 'r', 'e', 'a', 'd', 'e', 'r'}
	secondTargetAddr := common.Address{'t', 'a', 'r', 'g', 'e', 't', '2'}

	// Returns the raw bytes "hello".
	successCode := common.FromHex("0x6468656c6c6f6000526005601bf3")
	// Returns the raw bytes "world".
	secondSuccessCode := common.FromHex("0x64776f726c646000526005601bf3")

	// Reverts with the raw bytes "oops".
	revertCode := common.FromHex("0x636f6f70736000526004601cfd")

	revertData := []byte("oops")
	revertSelector := crypto.Keccak256([]byte("TargetCallReverted(uint64,bytes)"))[:4]

	successOutput := abiEncodeBytesForTest(t, []byte("hello"))
	secondSuccessOutput := abiEncodeBytesForTest(t, []byte("world"))

	revertOutput := abiEncodeTargetRevertForTest(t, 0, revertData)

	tests := []struct {
		name             string
		targetCode       []byte
		authorizedReader common.Address
		wantStatus       uint64
		wantOutput       []byte
		secondTargetCode []byte
		readIndex        uint64
	}{
		{
			name:             "authorized success",
			targetCode:       successCode,
			authorizedReader: intermediaryAddr,
			wantStatus:       types.ReceiptStatusSuccessful,
			wantOutput:       successOutput,
		},
		{
			name:             "unauthorized reader",
			targetCode:       successCode,
			authorizedReader: unauthorizedAddr,
			wantStatus:       types.ReceiptStatusFailed,
		},
		{
			name:             "target revert is returned as custom error",
			targetCode:       revertCode,
			authorizedReader: intermediaryAddr,
			wantStatus:       types.ReceiptStatusSuccessful,
			wantOutput:       revertOutput,
		},
		{
			name:             "second request index",
			targetCode:       successCode,
			secondTargetCode: secondSuccessCode,
			authorizedReader: intermediaryAddr,
			readIndex:        1,
			wantStatus:       types.ReceiptStatusSuccessful,
			wantOutput:       secondSuccessOutput,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := loggingtest.New(t, logging.Warn)
			ctx := logger.CancelOnError(t.Context())

			config := saetest.ChainConfig()
			signer := types.LatestSigner(config)
			wallet := saetest.NewUNSAFEWallet(t, 1, signer)

			alloc := saetest.MaxAllocFor(wallet.Addresses()...)
			alloc[targetAddr] = types.Account{Code: tt.targetCode}
			if tt.secondTargetCode != nil {
				alloc[secondTargetAddr] = types.Account{Code: tt.secondTargetCode}
			}

			handler, err := evmcall.NewEVMHandler(evmcall.Config{
				ChainConfig:       config,
				ChainContext:      evmcallTestChainContext{},
				PrecompileAddress: handlerAddr,
				MaxRequests:       2,
				MaxGasPerRequest:  100_000,
				Priority:          1,
			})
			require.NoErrorf(t, err, "create EVMHandler for test case %q", tt.name)

			intermediaryPrecompile := func(env vm.PrecompileEnvironment, input []byte) ([]byte, error) {
				ret, err := env.Call(
					handlerAddr,
					input,
					env.Gas(),
					uint256.NewInt(0),
				)
				if err != nil {
					// Catch only the handler's encoded target-revert error.
					if err != vm.ErrExecutionReverted ||
						!bytes.HasPrefix(ret, revertSelector) {
						return nil, err
					}
				}

				env.StateDB().AddLog(&types.Log{
					Address: intermediaryAddr,
					Data:    ret,
				})
				return ret, nil
			}

			exec, chain := NewExecutor(
				t,
				logger,
				rawdb.NewMemoryDatabase(),
				config,
				alloc,
				handlerAddr,
				handler,
				4,
				4,
				WithExtraPrecompile(intermediaryAddr, intermediaryPrecompile),
			)
			// TODO: We only get the context after we create the exec, but in order to
			// create the exec we need to create the handler that takes in
			// a context, so we need the dummy.
			// var _ = exec.ChainContext() // so you don't need the test dummy

			request := evmcall.NewRequestTuple(
				handlerAddr,
				targetAddr,
				nil,
				100_000,
				tt.authorizedReader,
			)

			requests := types.AccessList{request}
			if tt.secondTargetCode != nil {
				secondRequest := evmcall.NewRequestTuple(
					handlerAddr,
					secondTargetAddr,
					nil,
					100_000,
					tt.authorizedReader,
				)
				requests = append(requests, secondRequest)
			}

			reader := intermediaryAddr
			tx := wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
				To:         &reader,
				Data:       getResultInput(t, tt.readIndex),
				AccessList: requests,
				Gas:        1_000_000,
				GasFeeCap:  big.NewInt(100),
			})

			block := chain.NewBlock(t, types.Transactions{tx})
			require.NoErrorf(t, exec.Enqueue(ctx, block), "enqueue block for test case %q", tt.name)
			require.NoErrorf(t, block.WaitUntilExecuted(ctx), "wait until block executes for test case %q", tt.name)

			receipts := block.Receipts()
			require.Lenf(t, receipts, 1, "case %q, request index %d", tt.name, tt.readIndex)

			var wantLogs []*types.Log
			if tt.wantOutput != nil {
				wantLogs = []*types.Log{{
					Address: intermediaryAddr,
					Data:    tt.wantOutput,
				}}
			}
			wantReceipt := &types.Receipt{
				Status: tt.wantStatus,
				Logs:   wantLogs,
			}

			ignore := cmp.Options{
				cmpopts.IgnoreFields(
					types.Receipt{},
					"Type",
					"Bloom",
					"EffectiveGasPrice",
					"BlockHash",
					"BlockNumber",
					"TxHash",
					"GasUsed",
					"CumulativeGasUsed",
					"GasExecuted",
				),
				cmpopts.IgnoreFields(
					types.Log{},
					"BlockNumber",
					"TxHash",
					"TxIndex",
					"BlockHash",
					"Index",
				),
				cmpopts.EquateEmpty(),
			}
			if diff := cmp.Diff(wantReceipt, receipts[0], ignore, cmputils.BigInts()); diff != "" {
				t.Errorf(
					"case %q, request index %d: receipt diff (-want +got):\n%s",
					tt.name,
					tt.readIndex,
					diff,
				)
			}
		})
	}
}
