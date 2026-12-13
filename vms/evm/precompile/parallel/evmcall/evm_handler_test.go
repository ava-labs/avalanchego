package evmcall

import (
	"encoding/binary"
	"fmt"
	"math/big"
	"testing"

	"github.com/ava-labs/libevm/accounts/abi"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/consensus"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/crypto"
	"github.com/ava-labs/libevm/params"
	"github.com/stretchr/testify/require"

	parallel "github.com/ava-labs/libevm/libevm/precompiles/parallel"
)

func makeEVMRequestTupleForTest(
	precompile common.Address,
	target common.Address,
	input []byte,
	gasLimit uint64,
	reader common.Address,
) types.AccessTuple {
	chunkCount := (len(input) + 31) / 32
	keys := make([]common.Hash, 2+chunkCount)

	// store the 20 byte target address
	copy(keys[0][0:20], target[:])

	// store the calldata length
	binary.BigEndian.PutUint64(keys[0][20:28], uint64(len(input)))

	// Split the big-endian gas limit across the end of keys[0]
	// and the beginning of keys[1].
	var gasLimitBytes [8]byte
	binary.BigEndian.PutUint64(gasLimitBytes[:], gasLimit)
	copy(keys[0][28:32], gasLimitBytes[:4])
	copy(keys[1][0:4], gasLimitBytes[4:])

	// store reader
	// The remaining keys[1][24:32] bytes stay zero as padding.
	copy(keys[1][4:24], reader[:])

	// store the calldata in 32 byte chunk. the final key remain zero padded

	for i := 0; i < chunkCount; i++ {
		start := i * 32
		end := start + 32

		if end > len(input) {
			end = len(input)
		}
		copy(keys[2+i][:], input[start:end])
	}

	return types.AccessTuple{
		Address:     precompile,
		StorageKeys: keys,
	}
}

func indexedTxWithAccessListForTest(accessList types.AccessList) parallel.IndexedTx {
	return parallel.IndexedTx{
		Transaction: types.NewTx(&types.AccessListTx{AccessList: accessList}),
	}
}

func TestParseEVMRequests_DataChunkBoundaries(t *testing.T) {
	precompile := common.Address{0x10}
	target := common.Address{0x20}
	gasLimit := uint64(100_000)
	reader := common.Address{0x30}

	for _, length := range []int{0, 1, 31, 32, 33} {
		t.Run(fmt.Sprintf("length_%d", length), func(t *testing.T) {
			input := make([]byte, length)
			for i := range input {
				input[i] = byte(i + 1)
			}
			tuple := makeEVMRequestTupleForTest(precompile, target, input, gasLimit, reader)
			tx := indexedTxWithAccessListForTest(types.AccessList{tuple})

			got, ok := parseEVMRequests(tx, precompile, 4)
			require.True(t, ok)
			require.Len(t, got, 1)
			require.Equal(t, target, got[0].target)
			require.Equal(t, input, got[0].input)
			require.Equal(t, gasLimit, got[0].gasLimit)
		})
	}
}

func TestParseEVMRequests_MultipleRequestsAndUnrelatedTuple(t *testing.T) {
	precompile := common.Address{0x10}
	otherAddress := common.Address{0x11}
	firstTarget := common.Address{0x20}
	secondTarget := common.Address{0x21}
	firstInput := []byte{0xaa, 0xbb}
	secondInput := []byte{0xcc}
	gasLimit := uint64(100_000)
	reader := common.Address{0x40}

	accessList := types.AccessList{
		makeEVMRequestTupleForTest(precompile, firstTarget, firstInput, gasLimit, reader),
		makeEVMRequestTupleForTest(otherAddress, common.Address{0x30}, []byte{0xdd}, gasLimit, reader),
		makeEVMRequestTupleForTest(precompile, secondTarget, secondInput, gasLimit, reader),
	}

	tx := indexedTxWithAccessListForTest(accessList)

	got, ok := parseEVMRequests(tx, precompile, 2)
	require.True(t, ok)
	require.Len(t, got, 2)
	require.Equal(t, firstTarget, got[0].target)
	require.Equal(t, firstInput, got[0].input)
	require.Equal(t, secondTarget, got[1].target)
	require.Equal(t, secondInput, got[1].input)
}

func TestParseEVMRequests_RejectsMalformedRequests(t *testing.T) {
	precompile := common.Address{0x10}
	otherAddress := common.Address{0x11}
	target := common.Address{0x20}
	reader := common.Address{0x30}

	makeValidRequest := func(address common.Address, input []byte, gasLimit uint64, reader common.Address) types.AccessTuple {
		return makeEVMRequestTupleForTest(address, target, input, gasLimit, reader)
	}

	noHandlerTuple := makeValidRequest(otherAddress, nil, 100_000, reader)

	tooFewKeysTuple := makeValidRequest(precompile, nil, 100_000, reader)
	tooFewKeysTuple.StorageKeys = tooFewKeysTuple.StorageKeys[:1]

	badMetadataPaddingTuple := makeValidRequest(precompile, nil, 100_000, reader)
	badMetadataPaddingTuple.StorageKeys[1][31] = 1

	zeroReaderTuple := makeValidRequest(precompile, nil, 100_000, common.Address{})

	zeroGasTuple := makeValidRequest(precompile, nil, 0, reader)

	mismatchedChunkTuple := makeValidRequest(precompile, make([]byte, 33), 100_000, reader)
	mismatchedChunkTuple.StorageKeys = mismatchedChunkTuple.StorageKeys[:3]

	badCalldataPaddingTuple := makeValidRequest(precompile, []byte{0xaa}, 100_000, reader)
	badCalldataPaddingTuple.StorageKeys[2][1] = 1

	oversizedLengthTuple := makeValidRequest(precompile, []byte{0xaa}, 100_000, reader)
	binary.BigEndian.PutUint64(oversizedLengthTuple.StorageKeys[0][20:28], ^uint64(0))

	validTuple := makeValidRequest(precompile, nil, 100_000, reader)

	tests := []struct {
		name        string
		accessList  types.AccessList
		maxRequests int
	}{
		{
			name:        "no handler tuple",
			accessList:  types.AccessList{noHandlerTuple},
			maxRequests: 4,
		},
		{
			name:        "max requests is zero",
			accessList:  types.AccessList{validTuple},
			maxRequests: 0,
		},
		{
			name:        "fewer than two header keys",
			accessList:  types.AccessList{tooFewKeysTuple},
			maxRequests: 4,
		},
		{
			name:        "nonzero metadata padding",
			accessList:  types.AccessList{badMetadataPaddingTuple},
			maxRequests: 4,
		},
		{
			name:        "zero reader",
			accessList:  types.AccessList{zeroReaderTuple},
			maxRequests: 4,
		},
		{
			name:        "zero gas limit",
			accessList:  types.AccessList{zeroGasTuple},
			maxRequests: 4,
		},
		{
			name:        "chunk count does not match calldata length",
			accessList:  types.AccessList{mismatchedChunkTuple},
			maxRequests: 4,
		},
		{
			name:        "nonzero calldata padding",
			accessList:  types.AccessList{badCalldataPaddingTuple},
			maxRequests: 4,
		},
		{
			name: "calldata length exceeds max int",
			accessList: types.AccessList{
				oversizedLengthTuple,
			},
			maxRequests: 4,
		},
		{
			name: "more requests than allowed",
			accessList: types.AccessList{
				validTuple,
				validTuple,
			},
			maxRequests: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := indexedTxWithAccessListForTest(tt.accessList)

			got, ok := parseEVMRequests(tx, precompile, tt.maxRequests)

			require.False(t, ok)
			require.Nil(t, got)
		})
	}
}

func TestEVMHandler_ScheduleAcceptsAndCachesRequests(t *testing.T) {
	precompile := common.Address{0x10}
	firstTarget := common.Address{0x20}
	secondTarget := common.Address{0x21}
	reader := common.Address{0x30}

	accessList := types.AccessList{
		makeEVMRequestTupleForTest(precompile, firstTarget, []byte{0xaa}, 100, reader),
		makeEVMRequestTupleForTest(precompile, secondTarget, []byte{0xbb}, 200, reader),
	}
	tx := indexedTxWithAccessListForTest(accessList)

	handler := &EVMHandler{
		precompileAddress: precompile,
		maxRequests:       2,
		maxGasPerRequest:  500,
		priority:          7,
	}

	got, ok := handler.Schedule(tx, vm.BlockContext{})

	require.True(t, ok)
	require.Equal(t, parallel.Schedule{
		Priority: 7,
		Gas:      300,
	}, got)

	cached, exists := handler.requestsByTxHash[tx.Hash()]
	require.True(t, exists)
	require.Len(t, cached, 2)
	require.Equal(t, firstTarget, cached[0].target)
	require.Equal(t, []byte{0xaa}, cached[0].input)
	require.Equal(t, uint64(100), cached[0].gasLimit)
	require.Equal(t, reader, cached[0].reader)
	require.Equal(t, secondTarget, cached[1].target)
	require.Equal(t, []byte{0xbb}, cached[1].input)
	require.Equal(t, uint64(200), cached[1].gasLimit)
	require.Equal(t, reader, cached[1].reader)
}

func TestEVMHandler_ScheduleRejectsInvalidGas(t *testing.T) {
	precompile := common.Address{0x10}
	target := common.Address{0x20}
	reader := common.Address{0x30}
	maxUint64 := ^uint64(0)

	tests := []struct {
		name             string
		gasLimits        []uint64
		maxGasPerRequest uint64
	}{
		{
			name:             "zero configured maximum",
			gasLimits:        []uint64{100},
			maxGasPerRequest: 0,
		},
		{
			name:             "request exceeds configured maximum",
			gasLimits:        []uint64{100},
			maxGasPerRequest: 99,
		},
		{
			name:             "sum overflows uint64",
			gasLimits:        []uint64{maxUint64, 1},
			maxGasPerRequest: maxUint64,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accessList := make(types.AccessList, len(tt.gasLimits))
			for i, gasLimit := range tt.gasLimits {
				accessList[i] = makeEVMRequestTupleForTest(
					precompile,
					target,
					nil,
					gasLimit,
					reader,
				)
			}
			tx := indexedTxWithAccessListForTest(accessList)

			handler := &EVMHandler{
				precompileAddress: precompile,
				maxRequests:       len(tt.gasLimits),
				maxGasPerRequest:  tt.maxGasPerRequest,
			}

			got, ok := handler.Schedule(tx, vm.BlockContext{})

			require.False(t, ok)
			require.Equal(t, parallel.Schedule{}, got)
			_, cached := handler.requestsByTxHash[tx.Hash()]
			require.False(t, cached)
		})
	}
}

func getResultInputForTest(index uint64) []byte {
	input := make([]byte, 4+32)
	copy(input[:4], getResultSelector)
	binary.BigEndian.PutUint64(input[4+24:], index)
	return input
}

func TestParseGetResultInput(t *testing.T) {
	wrongSelector := getResultInputForTest(1)
	wrongSelector[0] ^= 0xff

	nonzeroPadding := getResultInputForTest(1)
	nonzeroPadding[4] = 1

	tests := []struct {
		name      string
		input     []byte
		wantIndex uint64
		wantOK    bool
	}{
		{
			name:      "index zero",
			input:     getResultInputForTest(0),
			wantIndex: 0,
			wantOK:    true,
		},
		{
			name:      "index one",
			input:     getResultInputForTest(1),
			wantIndex: 1,
			wantOK:    true,
		},
		{
			name:      "maximum uint64 index",
			input:     getResultInputForTest(^uint64(0)),
			wantIndex: ^uint64(0),
			wantOK:    true,
		},
		{
			name:   "input too short",
			input:  getResultInputForTest(1)[:35],
			wantOK: false,
		},
		{
			name:   "input too long",
			input:  append(getResultInputForTest(1), 0),
			wantOK: false,
		},
		{
			name:   "wrong selector",
			input:  wrongSelector,
			wantOK: false,
		},
		{
			name:   "nonzero uint64 padding",
			input:  nonzeroPadding,
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotIndex, ok := parseGetResultInput(tt.input)

			require.Equal(t, tt.wantOK, ok)
			if tt.wantOK {
				require.Equal(t, tt.wantIndex, gotIndex)
			} else {
				require.Zero(t, gotIndex)
			}
		})
	}
}
func TestEncodeABIBytes(t *testing.T) {
	bytesType, err := abi.NewType("bytes", "", nil)
	require.NoError(t, err)
	arguments := abi.Arguments{{Type: bytesType}}

	for _, length := range []int{0, 1, 31, 32, 33} {
		t.Run(fmt.Sprintf("length_%d", length), func(t *testing.T) {
			value := make([]byte, length)
			for i := range value {
				value[i] = byte(i + 1)
			}

			encoded := encodeABIBytes(value)

			paddedLength := (length + 31) / 32 * 32
			require.Len(t, encoded, 64+paddedLength)

			decoded, err := arguments.Unpack(encoded)
			require.NoError(t, err)
			require.Len(t, decoded, 1)
			require.Equal(t, value, decoded[0])
		})
	}
}

func TestEncodeTargetCallReverted(t *testing.T) {
	uint64Type, err := abi.NewType("uint64", "", nil)
	require.NoError(t, err)
	bytesType, err := abi.NewType("bytes", "", nil)
	require.NoError(t, err)

	arguments := abi.Arguments{
		{Type: uint64Type},
		{Type: bytesType},
	}
	wantSelector := crypto.Keccak256([]byte("TargetCallReverted(uint64,bytes)"))[:4]

	for _, length := range []int{0, 1, 31, 32, 33} {
		t.Run(fmt.Sprintf("revert_data_length_%d", length), func(t *testing.T) {
			const requestIndex = uint64(7)

			revertData := make([]byte, length)
			for i := range revertData {
				revertData[i] = byte(i + 1)
			}

			encoded := encodeTargetCallReverted(requestIndex, revertData)

			require.GreaterOrEqual(t, len(encoded), 4)
			require.Equal(t, wantSelector, encoded[:4])

			decoded, err := arguments.Unpack(encoded[4:])
			require.NoError(t, err)
			require.Len(t, decoded, 2)
			require.Equal(t, requestIndex, decoded[0])
			require.Equal(t, revertData, decoded[1])
		})
	}
}

type evmHandlerTestChainContext struct{}

func (evmHandlerTestChainContext) GetHeader(common.Hash, uint64) *types.Header {
	return nil
}

func (evmHandlerTestChainContext) Engine() consensus.Engine {
	return evmHandlerTestEngine{}
}

type evmHandlerTestEngine struct {
	consensus.Engine
}

func (evmHandlerTestEngine) Author(header *types.Header) (common.Address, error) {
	return header.Coinbase, nil
}

func validEVMHandlerConfigForTest() Config {
	return Config{
		ChainConfig:       new(params.ChainConfig),
		ChainContext:      evmHandlerTestChainContext{},
		PrecompileAddress: common.Address{0x10},
		MaxRequests:       2,
		MaxGasPerRequest:  100_000,
		Priority:          7,
	}
}

func TestNewEVMHandlerRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{
			name: "nil chain config",
			mutate: func(config *Config) {
				config.ChainConfig = nil
			},
		},
		{
			name: "nil chain context",
			mutate: func(config *Config) {
				config.ChainContext = nil
			},
		},
		{
			name: "zero max requests",
			mutate: func(config *Config) {
				config.MaxRequests = 0
			},
		},
		{
			name: "negative max requests",
			mutate: func(config *Config) {
				config.MaxRequests = -1
			},
		},
		{
			name: "zero max gas per request",
			mutate: func(config *Config) {
				config.MaxGasPerRequest = 0
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := validEVMHandlerConfigForTest()
			tt.mutate(&config)

			handler, err := NewEVMHandler(config)

			require.Error(t, err)
			require.Nil(t, handler)
		})
	}
}

func TestNewEVMHandlerAcceptsValidConfig(t *testing.T) {
	config := validEVMHandlerConfigForTest()

	handler, err := NewEVMHandler(config)

	require.NoError(t, err)
	require.NotNil(t, handler)
	require.Same(t, config.ChainConfig, handler.chainConfig)
	require.Equal(t, config.ChainContext, handler.chainContext)
	require.Equal(t, config.PrecompileAddress, handler.precompileAddress)
	require.Equal(t, config.MaxRequests, handler.maxRequests)
	require.Equal(t, config.MaxGasPerRequest, handler.maxGasPerRequest)
	require.Equal(t, config.Priority, handler.priority)
	require.Nil(t, handler.requestsByTxHash)
}
func TestEVMHandler_AfterBlockClearsRequestCache(t *testing.T) {
	cacheKey := common.Hash{0x01}
	handler := &EVMHandler{
		requestsByTxHash: map[common.Hash]evmRequests{
			cacheKey: evmRequests{{
				target: common.Address{0x20},
				input:  []byte{0xaa},
			}},
		},
	}

	handler.AfterBlock(nil, struct{}{}, nil, nil)

	require.Nil(t, handler.requestsByTxHash)
}

//////////////////// Process unit tests //////////

type evmHandlerProcessTestEnv struct {
	handler      *EVMHandler
	sdb          *state.StateDB
	tx           parallel.IndexedTx
	blockContext vm.BlockContext
	target       common.Address
	reader       common.Address
	txOrigin     common.Address
}

func newEVMHandlerProcessTestEnv(
	t *testing.T,
	targetCode []byte,
	requestCount int,
) evmHandlerProcessTestEnv {
	t.Helper()

	chainConfig := params.TestChainConfig
	precompile := common.Address{0x10}
	target := common.Address{0x20}
	reader := common.Address{0x30}

	handler, err := NewEVMHandler(Config{
		ChainConfig:       chainConfig,
		ChainContext:      evmHandlerTestChainContext{},
		PrecompileAddress: precompile,
		MaxRequests:       requestCount,
		MaxGasPerRequest:  100_000,
	})
	require.NoError(t, err)

	header := &types.Header{
		Number:     big.NewInt(1),
		Time:       1,
		Difficulty: big.NewInt(0),
		GasLimit:   1_000_000,
		BaseFee:    big.NewInt(1),
	}
	blockContext := handler.BeforeBlock(nil, header)

	accessList := make(types.AccessList, requestCount)
	for i := range accessList {
		accessList[i] = makeEVMRequestTupleForTest(
			precompile,
			target,
			nil,
			100_000,
			reader,
		)
	}

	key, err := crypto.HexToECDSA("b71c71a67e1177ad4e901695e1b4b9ee17ae16c6668d313eac2f96dbcda3f291")
	require.NoError(t, err)

	txTo := target
	unsignedTx := types.NewTx(&types.DynamicFeeTx{
		ChainID:    chainConfig.ChainID,
		GasTipCap:  big.NewInt(1),
		GasFeeCap:  big.NewInt(2),
		Gas:        500_000,
		To:         &txTo,
		Value:      big.NewInt(0),
		AccessList: accessList,
	})
	signedTx, err := types.SignTx(unsignedTx, types.LatestSigner(chainConfig), key)
	require.NoError(t, err)

	indexedTx := parallel.IndexedTx{
		Index:       0,
		Transaction: signedTx,
	}
	_, scheduled := handler.Schedule(indexedTx, blockContext)
	require.True(t, scheduled)

	sdb, err := state.New(
		types.EmptyRootHash,
		state.NewDatabase(rawdb.NewMemoryDatabase()),
		nil,
	)
	require.NoError(t, err)

	sdb.CreateAccount(target)
	sdb.SetCode(target, targetCode)
	sdb.Finalise(true)
	sdb.SetTxContext(signedTx.Hash(), 0)

	return evmHandlerProcessTestEnv{
		handler:      handler,
		sdb:          sdb,
		tx:           indexedTx,
		blockContext: blockContext,
		target:       target,
		reader:       reader,
		txOrigin:     crypto.PubkeyToAddress(key.PublicKey),
	}
}

func TestEVMHandler_ProcessUsesReaderAndIsolatesRequests(t *testing.T) {
	// Return CALLER and ORIGIN as two 32-byte words.
	code := common.FromHex("0x336000523260205260406000f3")
	env := newEVMHandlerProcessTestEnv(t, code, 2)

	require.False(t, env.sdb.AddressInAccessList(env.target))

	results := env.handler.Process(
		env.sdb,
		env.tx,
		env.blockContext,
		struct{}{},
	)

	require.Len(t, results, 2)
	for _, result := range results {
		require.NoError(t, result.Err)
		require.Len(t, result.Ret, 64)

		gotCaller := common.BytesToAddress(result.Ret[12:32])
		gotOrigin := common.BytesToAddress(result.Ret[44:64])
		require.Equal(t, env.reader, gotCaller)
		require.Equal(t, env.txOrigin, gotOrigin)
		require.Positive(t, result.RemainingGas)
	}

	// Both calls used the same gas, so the first call did not leave state
	// behind for the second call.
	require.Equal(t, results[0].RemainingGas, results[1].RemainingGas)
	require.False(t, env.sdb.AddressInAccessList(env.target))
}

func TestEVMHandler_ProcessPreservesTargetRevert(t *testing.T) {
	// Revert with the raw bytes "oops".
	code := common.FromHex("0x636f6f70736000526004601cfd")
	env := newEVMHandlerProcessTestEnv(t, code, 1)

	results := env.handler.Process(
		env.sdb,
		env.tx,
		env.blockContext,
		struct{}{},
	)

	require.Len(t, results, 1)
	require.Equal(t, vm.ErrExecutionReverted, results[0].Err)
	require.Equal(t, []byte("oops"), results[0].Ret)
}

func TestNewRequestTuple(t *testing.T) {
	precompile := common.Address{0x10}
	target := common.Address{0x20}
	reader := common.Address{0x30}
	gasLimit := uint64(100_000)

	for _, length := range []int{0, 1, 31, 32, 33} {
		t.Run(fmt.Sprintf("length_%d", length), func(t *testing.T) {
			input := make([]byte, length)
			for i := range input {
				input[i] = byte(i + 1)
			}

			tuple := NewRequestTuple(
				precompile,
				target,
				input,
				gasLimit,
				reader,
			)

			require.Equal(t, precompile, tuple.Address)

			chunkCount := (length + calldataChunkSize - 1) / calldataChunkSize
			require.Len(t, tuple.StorageKeys, 2+chunkCount)

			keys := tuple.StorageKeys
			require.Equal(t, target, common.BytesToAddress(keys[0][0:20]))
			require.Equal(t, uint64(length), binary.BigEndian.Uint64(keys[0][20:28]))

			var encodedGasLimit [8]byte
			copy(encodedGasLimit[0:4], keys[0][28:32])
			copy(encodedGasLimit[4:8], keys[1][0:4])
			require.Equal(t, gasLimit, binary.BigEndian.Uint64(encodedGasLimit[:]))

			require.Equal(t, reader, common.BytesToAddress(keys[1][4:24]))
			require.Equal(t, make([]byte, 8), keys[1][24:32])

			gotInput := make([]byte, 0, len(keys[2:])*calldataChunkSize)
			for _, key := range keys[2:] {
				gotInput = append(gotInput, key[:]...)
			}
			gotInput = gotInput[:length]
			require.Equal(t, input, gotInput)

			if remainder := length % calldataChunkSize; remainder != 0 {
				lastKey := keys[len(keys)-1]
				require.Equal(t, make([]byte, calldataChunkSize-remainder), lastKey[remainder:])
			}
		})
	}
}
