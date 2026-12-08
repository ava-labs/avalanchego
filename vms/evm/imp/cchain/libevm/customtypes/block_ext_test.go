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
	"github.com/ava-labs/libevm/rlp"
	"github.com/ava-labs/libevm/trie"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/utils"
)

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
			name:   "nil_extra",
			header: WithHeaderExtra(&types.Header{}, nil),
			want:   WithHeaderExtra(copiedEmpty(), nil),
		},
		{
			name:   "empty_extra",
			header: WithHeaderExtra(&types.Header{}, &HeaderExtra{}),
			want:   WithHeaderExtra(copiedEmpty(), &HeaderExtra{}),
		},
		{
			name:   "filled",
			header: utils.First(headerWithNonZeroFields()),
			want:   utils.First(headerWithNonZeroFields()),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := types.CopyHeader(test.header)
			require.Equal(t, test.want, got, "types.CopyHeader()")
			require.Equal(t, GetHeaderExtra(test.want), GetHeaderExtra(got), "GetHeaderExtra(types.CopyHeader())")
		})
	}
}

// TestCopyHeaderDeepCopiesExtra checks that [HeaderExtra.PostCopy] clones
// every pointer field, which require.Equal can't tell from aliasing.
func TestCopyHeaderDeepCopiesExtra(t *testing.T) {
	t.Parallel()

	header, extra := headerWithNonZeroFields()
	src := reflect.ValueOf(extra).Elem()
	got := reflect.ValueOf(GetHeaderExtra(types.CopyHeader(header))).Elem()
	for i := range src.NumField() {
		field := src.Type().Field(i)
		if !field.IsExported() || field.Type.Kind() != reflect.Pointer {
			continue
		}
		require.False(t, src.Field(i).IsNil(), "headerWithNonZeroFields() leaves %s nil", field.Name)
		require.NotEqual(t, src.Field(i).UnsafePointer(), got.Field(i).UnsafePointer(), "%s shares memory with the original", field.Name)
	}
}

// blockWithNonZeroFields returns a block carrying a transaction, an uncle,
// withdrawals and a [BlockBodyExtra] with every field set.
func blockWithNonZeroFields() (*types.Block, *BlockBodyExtra) {
	header := WithHeaderExtra(
		&types.Header{
			ParentHash: common.Hash{1},
		},
		&HeaderExtra{
			ExtDataHash: common.Hash{2},
		},
	)

	tx := types.NewTransaction(1, common.Address{2}, big.NewInt(3), 4, big.NewInt(5), []byte{6})
	txs := []*types.Transaction{tx}

	uncle := WithHeaderExtra(
		&types.Header{
			Difficulty: big.NewInt(7),
			Number:     big.NewInt(8),
			ParentHash: common.Hash{9},
		},
		&HeaderExtra{
			ExtDataHash: common.Hash{10},
		},
	)
	uncles := []*types.Header{uncle}

	receipts := []*types.Receipt{{PostState: []byte{11}}}

	block := types.NewBlock(header, txs, uncles, receipts, trie.NewStackTrie(nil))
	withdrawals := []*types.Withdrawal{{Index: 12}}
	block = block.WithWithdrawals(withdrawals)
	extra := &BlockBodyExtra{
		Version: 13,
		ExtData: &[]byte{14},
	}
	return WithBlockExtra(block, extra), extra
}

func TestBlockExtraRLP(t *testing.T) {
	t.Parallel()

	block, extra := blockWithNonZeroFields()
	allFieldsSet(t, extra)
	encoded, err := rlp.EncodeToBytes(block)
	require.NoError(t, err, "rlp.EncodeToBytes(block)")

	// Golden data from coreth's codec. WARNING: changing these values can break
	// backwards compatibility with extreme consequences.
	const wantHex = "f90446f9020ea00100000000000000000000000000000000000000000000000000000000000000a008539331084089cedbaf7771d0f5f69847f246e0676e4d96091a49c53c89360b940000000000000000000000000000000000000000a00000000000000000000000000000000000000000000000000000000000000000a04863dd4b78c4e439c248378fe140f4101d3c00a4efa87e474de54245f2aa14fda0be18e0b68619263d822ea3476f100a4eaa0bd7da2632b102a67be20b953fe494b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808080808080a00000000000000000000000000000000000000000000000000000000000000000880000000000000000a00200000000000000000000000000000000000000000000000000000000000000dedd0105049402000000000000000000000000000000000000000306808080f90211f9020ea00900000000000000000000000000000000000000000000000000000000000000a00000000000000000000000000000000000000000000000000000000000000000940000000000000000000000000000000000000000a00000000000000000000000000000000000000000000000000000000000000000a00000000000000000000000000000000000000000000000000000000000000000a00000000000000000000000000000000000000000000000000000000000000000b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000070880808080a00000000000000000000000000000000000000000000000000000000000000000880000000000000000a00a000000000000000000000000000000000000000000000000000000000000000d0e"

	require.Equal(t, wantHex, hex.EncodeToString(encoded), "golden data")

	decoded := new(types.Block)
	require.NoError(t, rlp.DecodeBytes(encoded, decoded), "rlp.DecodeBytes(block RLP)")
	require.Equal(t, block.Hash(), decoded.Hash(), "decoded Block.Hash()")
	require.Equal(t, extra, GetBlockExtra(decoded), "decoded BlockBodyExtra")
	require.Equal(t, GetHeaderExtra(block.Header()), GetHeaderExtra(decoded.Header()), "decoded HeaderExtra")
	require.Equal(t, GetHeaderExtra(block.Uncles()[0]), GetHeaderExtra(decoded.Uncles()[0]), "decoded uncle HeaderExtra")

	reencoded, err := rlp.EncodeToBytes(decoded)
	require.NoError(t, err, "rlp.EncodeToBytes(decoded block)")
	require.Equal(t, encoded, reencoded, "re-encoded block")
}

// TestBlockBodyExtraCopiedWithBlock checks that libevm deep-copies the extra
// when it derives a new block, via [BlockBodyExtra.Copy].
func TestBlockBodyExtraCopiedWithBlock(t *testing.T) {
	t.Parallel()

	block, extra := blockWithNonZeroFields()
	got := GetBlockExtra(block.WithBody(*block.Body()))
	require.Equal(t, extra, got, "GetBlockExtra(Block.WithBody())")
	(*got.ExtData)[0]++
	require.Equal(t, []byte{14}, *extra.ExtData, "Block.WithBody() shares ExtData with the original")
}

func TestBlockGetters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		blockExtra  *BlockBodyExtra
		wantVersion uint32
		wantExtData []byte
	}{
		{
			name:       "empty",
			blockExtra: &BlockBodyExtra{},
		},
		{
			name: "fields_set",
			blockExtra: &BlockBodyExtra{
				Version: 3,
				ExtData: &[]byte{4},
			},
			wantVersion: 3,
			wantExtData: []byte{4},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			block := types.NewBlock(WithHeaderExtra(&types.Header{}, &HeaderExtra{}), nil, nil, nil, trie.NewStackTrie(nil))
			block = WithBlockExtra(block, test.blockExtra)

			require.Equal(t, test.wantExtData, BlockExtData(block), "BlockExtData()")
			require.Equal(t, test.wantVersion, BlockVersion(block), "BlockVersion()")
		})
	}
}

func TestCalcExtDataHash(t *testing.T) {
	t.Parallel()

	// Golden: the hash every C-Chain block without atomic transactions commits
	// to. nil and empty ext data MUST hash identically.
	want := common.HexToHash("0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421")
	require.Equal(t, want, EmptyExtDataHash, "EmptyExtDataHash")
	require.Equal(t, want, CalcExtDataHash(nil), "CalcExtDataHash(nil)")
	require.Equal(t, want, CalcExtDataHash([]byte{}), "CalcExtDataHash(empty)")
	require.Equal(t, types.RLPHash([]byte{1}), CalcExtDataHash([]byte{1}), "CalcExtDataHash(non-empty)")
}

func TestNewBlock(t *testing.T) {
	t.Parallel()

	// This transaction is generated beforehand because of its unexported time field being set
	// on creation.
	testTx := types.NewTransaction(0, common.Address{1}, big.NewInt(2), 3, big.NewInt(4), []byte{5})

	tests := []struct {
		name      string
		header    *types.Header
		txs       []*types.Transaction
		receipts  []*types.Receipt
		extdata   []byte
		wantBlock func() *types.Block
	}{
		{
			name:   "empty",
			header: WithHeaderExtra(&types.Header{}, &HeaderExtra{}),
			wantBlock: func() *types.Block {
				header := WithHeaderExtra(&types.Header{}, &HeaderExtra{ExtDataHash: EmptyExtDataHash})
				block := types.NewBlock(header, nil, nil, nil, trie.NewStackTrie(nil))
				return WithBlockExtra(block, &BlockBodyExtra{ExtData: new([]byte)})
			},
		},
		{
			name:   "header_nil_extra",
			header: &types.Header{},
			wantBlock: func() *types.Block {
				header := WithHeaderExtra(&types.Header{}, &HeaderExtra{ExtDataHash: EmptyExtDataHash})
				block := types.NewBlock(header, nil, nil, nil, trie.NewStackTrie(nil))
				return WithBlockExtra(block, &BlockBodyExtra{ExtData: new([]byte)})
			},
		},
		{
			name: "ext_data_hash_recalculated",
			header: WithHeaderExtra(
				&types.Header{},
				&HeaderExtra{
					ExtDataHash: common.Hash{1}, // must be overwritten
				},
			),
			extdata: []byte{2},
			wantBlock: func() *types.Block {
				header := WithHeaderExtra(
					&types.Header{},
					&HeaderExtra{ExtDataHash: CalcExtDataHash([]byte{2})},
				)
				block := types.NewBlock(header, nil, nil, nil, trie.NewStackTrie(nil))
				return WithBlockExtra(block, &BlockBodyExtra{ExtData: &[]byte{2}})
			},
		},
		{
			name: "filled",
			header: WithHeaderExtra(
				&types.Header{GasLimit: 1},
				&HeaderExtra{
					ExtDataGasUsed: big.NewInt(3),
					BlockGasCost:   big.NewInt(4),
				},
			),
			txs:      []*types.Transaction{testTx},
			receipts: []*types.Receipt{{PostState: []byte{7}}},
			extdata:  []byte{8},
			wantBlock: func() *types.Block {
				header := WithHeaderExtra(
					&types.Header{GasLimit: 1},
					&HeaderExtra{
						ExtDataHash:    CalcExtDataHash([]byte{8}),
						ExtDataGasUsed: big.NewInt(3),
						BlockGasCost:   big.NewInt(4),
					},
				)
				block := types.NewBlock(header, []*types.Transaction{testTx}, nil, []*types.Receipt{{PostState: []byte{7}}}, trie.NewStackTrie(nil))
				return WithBlockExtra(block, &BlockBodyExtra{ExtData: &[]byte{8}})
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			block := NewBlock(test.header, test.txs, test.receipts, test.extdata)
			require.Equal(t, test.wantBlock(), block, "NewBlock()")
		})
	}
}

// TestBlockRPCJSONRoundTrip goes through [types.Block.PostRPCMarshal]
// and [types.Block.PostRPCUnmarshal], which are what ethapi and ethclient call.
func TestBlockRPCJSONRoundTrip(t *testing.T) {
	t.Parallel()

	newBlock := func() *types.Block {
		return types.NewBlock(WithHeaderExtra(&types.Header{}, &HeaderExtra{}), nil, nil, nil, trie.NewStackTrie(nil))
	}
	tests := []struct {
		name    string
		extData *[]byte
		want    *[]byte
	}{
		{
			// Nil ext data is marshalled as "0x", so it round-trips as empty.
			name: "nil",
			want: &[]byte{},
		},
		{
			name:    "empty",
			extData: &[]byte{},
			want:    &[]byte{},
		},
		{
			name:    "set",
			extData: &[]byte{1, 2, 3},
			want:    &[]byte{1, 2, 3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			in := WithBlockExtra(newBlock(), &BlockBodyExtra{ExtData: tt.extData})
			marshalled := map[string]any{}
			in.PostRPCMarshal(marshalled)
			raw, err := json.Marshal(marshalled)
			require.NoError(t, err, "json.Marshal(Block.PostRPCMarshal())")

			got := newBlock()
			require.NoError(t, got.PostRPCUnmarshal(raw), "Block.PostRPCUnmarshal(%s)", raw)
			require.Equal(t, tt.want, GetBlockExtra(got).ExtData, "GetBlockExtra(Block.PostRPCUnmarshal(%s)).ExtData", raw)
		})
	}

	err := newBlock().PostRPCUnmarshal([]byte(`{"blockExtraData":"zz"}`))
	require.ErrorAs(t, err, new(*json.UnmarshalTypeError), "Block.PostRPCUnmarshal(bad hex)")
}
