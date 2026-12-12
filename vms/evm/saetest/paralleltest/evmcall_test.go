package paralleltest

import (
	"bytes"
	"encoding/binary"
	"math/big"
	"testing"

	"github.com/ava-labs/libevm/accounts/abi"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/consensus"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/crypto"
	"github.com/ava-labs/avalanchego/vms/evm/precompiles/parallel/evmcall"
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

func makeEVMCallRequestTuple(
	precompile common.Address,
	target common.Address,
	input []byte,
	gasLimit uint64,
	reader common.Address,
) types.AccessTuple {
	chunkCount := (len(input) + 31) / 32 // we have intmath.CeilDiv for this
	keys := make([]common.Hash, 2+chunkCount)

	copy(keys[0][0:20], target[:])
	binary.BigEndian.PutUint64(keys[0][20:28], uint64(len(input)))

	var gasLimitBytes [8]byte
	binary.BigEndian.PutUint64(gasLimitBytes[:], gasLimit)
	copy(keys[0][28:32], gasLimitBytes[:4])
	copy(keys[1][0:4], gasLimitBytes[4:])
	copy(keys[1][4:24], reader[:])

	for i := 0; i < chunkCount; i++ {
		start := i * 32
		end := min(start+32, len(input))
		copy(keys[2+i][:], input[start:end]) // I think end is redundant because keys are 32 bytes and copy() does the min
	}

	return types.AccessTuple{
		Address:     precompile,
		StorageKeys: keys,
	}
}

func getResultInput(index uint64) []byte {
	input := make([]byte, 4+32)
	copy(input[:4], crypto.Keccak256([]byte("getResult(uint64)"))[:4])
	binary.BigEndian.PutUint64(input[4+24:], index)
	return input
}

func abiEncodeBytesForTest(t *testing.T, value []byte) []byte {
	t.Helper()

	bytesType, err := abi.NewType("bytes", "", nil)
	require.NoErrorf(t, err, "abi.NewType(%q, %q, nil)", "bytes", "") // see https://google.github.io/styleguide/go/decisions.html re useful test cases, and identifying the function +/- inputs

	encoded, err := (abi.Arguments{{Type: bytesType}}).Pack(value)
	require.NoError(t, err)
	return encoded
}

func abiEncodeTargetRevertForTest(t *testing.T, index uint64, revertData []byte) []byte {
	t.Helper()

	uint64Type, err := abi.NewType("uint64", "", nil)
	require.NoError(t, err)
	bytesType, err := abi.NewType("bytes", "", nil)
	require.NoError(t, err)

	arguments, err := (abi.Arguments{
		{Type: uint64Type},
		{Type: bytesType},
	}).Pack(index, revertData)
	require.NoError(t, err)

	selector := crypto.Keccak256([]byte("TargetCallReverted(uint64,bytes)"))[:4]
	return append(append([]byte(nil), selector...), arguments...)
}

func TestEVMHandler_PrecompileResults(t *testing.T) {
	handlerAddr := common.Address{'h', 'a', 'n', 'd', 'l', 'e', 'r'}
	readerAddr := common.Address{'r', 'e', 'a', 'd', 'e', 'r'}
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
			authorizedReader: readerAddr,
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
			authorizedReader: readerAddr,
			wantStatus:       types.ReceiptStatusSuccessful,
			wantOutput:       revertOutput,
		},
		{
			name:             "second request index",
			targetCode:       successCode,
			secondTargetCode: secondSuccessCode,
			authorizedReader: readerAddr,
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
			require.NoError(t, err)

			extraReader := func(env vm.PrecompileEnvironment, input []byte) ([]byte, error) {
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
					Address: readerAddr,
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
				WithExtraPrecompile(readerAddr, extraReader),
			)
			var _ = exec.ChainContext() // so you don't need the test dummy

			request := makeEVMCallRequestTuple(
				handlerAddr,
				targetAddr,
				nil,
				100_000,
				tt.authorizedReader,
			)

			requests := types.AccessList{request}
			if tt.secondTargetCode != nil {
				secondRequest := makeEVMCallRequestTuple(
					handlerAddr,
					secondTargetAddr,
					nil,
					100_000,
					tt.authorizedReader,
				)
				requests = append(requests, secondRequest)
			}

			reader := readerAddr
			tx := wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
				To:         &reader,
				Data:       getResultInput(tt.readIndex),
				AccessList: requests,
				Gas:        1_000_000,
				GasFeeCap:  big.NewInt(100),
			})

			block := chain.NewBlock(t, types.Transactions{tx})
			require.NoError(t, exec.Enqueue(ctx, block))
			require.NoError(t, block.WaitUntilExecuted(ctx))

			receipts := block.Receipts()
			require.Len(t, receipts, 1)

			var wantLogs []*types.Log
			if tt.wantOutput != nil {
				wantLogs = []*types.Log{{
					Address: readerAddr,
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
				t.Errorf("receipt diff (-want +got):\n%s", diff)
			}
		})
	}
}
