// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package customtypes

import (
	"encoding/hex"
	"encoding/json"
	"math/big"
	"reflect"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/crypto"
	"github.com/ava-labs/libevm/rlp"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/evm/acp226"
	"github.com/ava-labs/avalanchego/vms/evm/imp/dynamic"
)

func TestHeaderRLP(t *testing.T) {
	t.Parallel()

	got := testHeaderEncodeDecode(t, rlp.EncodeToBytes, rlp.DecodeBytes)

	// Golden data. WARNING: a header's RLP defines its hash, so if this
	// changes for any reason other than a new field being added, the hashes
	// of existing blocks change too.
	const wantHex = "f9023ca00100000000000000000000000000000000000000000000000000000000000000a00200000000000000000000000000000000000000000000000000000000000000940300000000000000000000000000000000000000a00400000000000000000000000000000000000000000000000000000000000000a00500000000000000000000000000000000000000000000000000000000000000a00600000000000000000000000000000000000000000000000000000000000000b901000700000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000008090a0b0c0da00e00000000000000000000000000000000000000000000000000000000000000880f00000000000000a015000000000000000000000000000000000000000000000000000000000000001016171213a0140000000000000000000000000000000000000000000000000000000000000018191a1b1c1d1e1f"

	require.Equal(t, wantHex, hex.EncodeToString(got), "Header RLP")

	wantHash := crypto.Keccak256Hash(common.FromHex(wantHex))
	require.Equal(t, wantHash, headerWithNonZeroFields().Hash(), "Header.Hash()")
}

func TestHeaderJSON(t *testing.T) {
	t.Parallel()

	// Note we ignore the returned encoded bytes because we don't
	// need to compare them to a JSON gold standard.
	_ = testHeaderEncodeDecode(t, json.Marshal, json.Unmarshal)
}

func testHeaderEncodeDecode(
	t *testing.T,
	encode func(any) ([]byte, error),
	decode func([]byte, any) error,
) (encoded []byte) {
	t.Helper()

	encoded, err := encode(headerWithNonZeroFields())
	require.NoError(t, err, "encode")

	got := new(types.Header)
	require.NoError(t, decode(encoded, got), "decode")

	want := headerWithNonZeroFields()
	want.WithdrawalsHash = nil
	require.Equal(t, want, got, "decoded header") // includes the HeaderExtra

	return encoded
}

// TestHeaderRLPHistoricalShapes pins the hash of a header ending at each
// point where an upgrade appended fields, so that reordering fields or
// changing how absent ones are encoded is caught.
//
// WARNING: existing hashes MUST NOT change. When fields are appended to the
// header, add a case here.
func TestHeaderRLPHistoricalShapes(t *testing.T) {
	t.Parallel()

	// Each case adds its fields to those of the cases before it.
	tests := []struct {
		name     string
		add      func(*types.Header, *HeaderExtra)
		wantHash string
	}{
		{
			name:     "legacy",
			add:      func(*types.Header, *HeaderExtra) {},
			wantHash: "0xe272980c8ef59ba764abb94b9acfaa81c66f6d21f7e409c94717f42acd7a26c6",
		},
		{
			name:     "ap3_base_fee",
			add:      func(h *types.Header, _ *HeaderExtra) { h.BaseFee = big.NewInt(7) },
			wantHash: "0xed36ac91e314208bc39a5f5881d9be35400d33e79705e638e98e28d4e8ffe71d",
		},
		{
			name: "ap4_block_gas_cost",
			add: func(_ *types.Header, e *HeaderExtra) {
				e.ExtDataGasUsed = big.NewInt(8)
				e.BlockGasCost = big.NewInt(9)
			},
			wantHash: "0x938ef82156f5fede5c1e0065a5ccc4723802c3c0f609ff0836be51eda26db217",
		},
		{
			name: "cancun_blob_gas",
			add: func(h *types.Header, _ *HeaderExtra) {
				h.BlobGasUsed = new(uint64(10))
				h.ExcessBlobGas = new(uint64(11))
				h.ParentBeaconRoot = &common.Hash{12}
			},
			wantHash: "0x44b26da4ac8204ece15a4ca545ff12e011a70aa9ba2dd0cc20f71bd6f7c960ed",
		},
		{
			name: "granite_min_delay",
			add: func(_ *types.Header, e *HeaderExtra) {
				e.TimeMilliseconds = new(uint64(13))
				e.MinDelayExcess = new(acp226.DelayExcess(14))
			},
			wantHash: "0x25ba859897f65d82d954498dc5a455e9bc8598d645c188c9011ef18617651d9c",
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			extra := &HeaderExtra{ExtDataHash: common.Hash{6}}
			header := WithHeaderExtra(&types.Header{
				ParentHash: common.Hash{1},
				Difficulty: big.NewInt(2),
				Number:     big.NewInt(3),
				GasLimit:   4,
				Extra:      []byte{5},
			}, extra)
			for _, prev := range tests[:i+1] {
				prev.add(header, extra)
			}
			require.Equal(t, common.HexToHash(tt.wantHash), header.Hash(), "Header.Hash()")

			encoded, err := rlp.EncodeToBytes(header)
			require.NoError(t, err, "rlp.EncodeToBytes(header)")
			decoded := new(types.Header)
			require.NoError(t, rlp.DecodeBytes(encoded, decoded), "rlp.DecodeBytes(header RLP)")
			require.Equal(t, header, decoded, "decoded header") // includes the HeaderExtra
		})
	}
}

func TestHeaderTimeMilliseconds(t *testing.T) {
	t.Parallel()

	h := WithHeaderExtra(&types.Header{Time: 12}, &HeaderExtra{})
	require.Equal(t, uint64(12_000), HeaderTimeMilliseconds(h), "pre-Granite falls back to Time*1000")
	GetHeaderExtra(h).TimeMilliseconds = new(uint64(12_345))
	require.Equal(t, uint64(12_345), HeaderTimeMilliseconds(h), "Granite TimeMilliseconds wins")
}

func TestHeaderWithNonZeroFields(t *testing.T) {
	t.Parallel()

	header := headerWithNonZeroFields()
	t.Run("Header", func(t *testing.T) { allFieldsSet(t, header) })
	t.Run("HeaderExtra", func(t *testing.T) { allFieldsSet(t, GetHeaderExtra(header)) })
}

// headerWithNonZeroFields returns a header whose fields, and those of its
// [HeaderExtra], are all non-zero.
//
// NOTE: They can be used to demonstrate that RLP and JSON round-trip encoding
// can recover all fields, but not that the encoded format is correct. This is
// very important as the RLP encoding of a [Header] defines its hash.
func headerWithNonZeroFields() *types.Header {
	header := &types.Header{
		ParentHash:       common.Hash{1},
		UncleHash:        common.Hash{2},
		Coinbase:         common.Address{3},
		Root:             common.Hash{4},
		TxHash:           common.Hash{5},
		ReceiptHash:      common.Hash{6},
		Bloom:            types.Bloom{7},
		Difficulty:       big.NewInt(8),
		Number:           big.NewInt(9),
		GasLimit:         10,
		GasUsed:          11,
		Time:             12,
		Extra:            []byte{13},
		MixDigest:        common.Hash{14},
		Nonce:            types.BlockNonce{15},
		BaseFee:          big.NewInt(16),
		WithdrawalsHash:  &common.Hash{17},
		BlobGasUsed:      new(uint64(18)),
		ExcessBlobGas:    new(uint64(19)),
		ParentBeaconRoot: &common.Hash{20},
	}
	extra := &HeaderExtra{
		ExtDataHash:         common.Hash{21},
		ExtDataGasUsed:      big.NewInt(22),
		BlockGasCost:        big.NewInt(23),
		TimeMilliseconds:    new(uint64(24)),
		MinDelayExcess:      new(acp226.DelayExcess(25)),
		TargetExponent:      new(dynamic.TargetExponent(26)),
		MinPriceExponent:    new(dynamic.PriceExponent(27)),
		SettledHeight:       new(uint64(28)),
		SettledGasUnix:      new(uint64(29)),
		SettledGasNumerator: new(uint64(30)),
		SettledExcess:       new(uint64(31)),
	}
	return WithHeaderExtra(header, extra)
}

// allFieldsSet checks that a test fixture sets every exported field, so that
// the round-trip tests using it cover each one.
func allFieldsSet[T types.Header | HeaderExtra | BlockBodyExtra](t *testing.T, x *T) {
	v := reflect.ValueOf(x).Elem()
	for i := range v.Type().NumField() {
		field := v.Type().Field(i)
		if !field.IsExported() {
			continue
		}

		t.Run(field.Name, func(t *testing.T) {
			fieldValue := v.Field(i)
			if fieldValue.Kind() == reflect.Slice {
				require.NotZerof(t, fieldValue.Len(), "field %q is empty", field.Name)
			} else {
				require.Falsef(t, fieldValue.IsZero(), "field %q is zero", field.Name)
			}
		})
	}
}

func TestCopyHeader(t *testing.T) {
	t.Parallel()

	copiedEmpty := func() *types.Header {
		return &types.Header{Difficulty: new(big.Int), Number: new(big.Int)}
	}
	tests := []struct {
		name         string
		header, want *types.Header
	}{
		{
			name:   "no_extra_attached",
			header: &types.Header{},
			// The copy gets an empty extra attached.
			want: WithHeaderExtra(copiedEmpty(), &HeaderExtra{}),
		},
		{
			name:   "empty_extra",
			header: WithHeaderExtra(&types.Header{}, &HeaderExtra{}),
			want:   WithHeaderExtra(copiedEmpty(), &HeaderExtra{}),
		},
		{
			name:   "filled",
			header: headerWithNonZeroFields(),
			want:   headerWithNonZeroFields(),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := types.CopyHeader(test.header)
			require.Equal(t, test.want, got, "types.CopyHeader()") // includes the HeaderExtra
		})
	}
}

// TestCopyHeaderDeepCopiesExtra checks that [HeaderExtra.PostCopy] clones
// every pointer field, which require.Equal can't tell from aliasing.
func TestCopyHeaderDeepCopiesExtra(t *testing.T) {
	t.Parallel()

	header := headerWithNonZeroFields()
	src := reflect.ValueOf(GetHeaderExtra(header)).Elem()
	got := reflect.ValueOf(GetHeaderExtra(types.CopyHeader(header))).Elem()
	for i := range src.NumField() {
		field := src.Type().Field(i)
		if !field.IsExported() || field.Type.Kind() != reflect.Pointer {
			continue
		}
		require.NotEqual(t, src.Field(i).UnsafePointer(), got.Field(i).UnsafePointer(), "%s shares memory with the original", field.Name)
	}
}
