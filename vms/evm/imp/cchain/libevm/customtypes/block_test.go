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

	// Golden data. WARNING: if this changes for any reason other than a new
	// field being added, existing blocks can no longer be parsed.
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

			block := WithBlockExtra(NewBlock(&types.Header{}, nil, nil, nil), test.blockExtra)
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
	require.Equal(t, common.HexToHash("0x5fe7f977e71dba2ea1a68e21057beebb9be2ac30c6410aa38d4f3fbe41dcffd2"), CalcExtDataHash([]byte{1}), "CalcExtDataHash(non-empty)")
}

func TestNewBlock(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		header          *types.Header
		txs             []*types.Transaction
		receipts        []*types.Receipt
		extdata         []byte
		wantExtDataHash common.Hash
	}{
		{
			name:            "empty",
			header:          WithHeaderExtra(&types.Header{}, &HeaderExtra{}),
			wantExtDataHash: EmptyExtDataHash,
		},
		{
			name:            "header_nil_extra",
			header:          &types.Header{},
			wantExtDataHash: EmptyExtDataHash,
		},
		{
			name: "ext_data_hash_recalculated",
			header: WithHeaderExtra(
				&types.Header{},
				&HeaderExtra{
					ExtDataHash: common.Hash{1}, // must be overwritten
				},
			),
			extdata:         []byte{2},
			wantExtDataHash: common.HexToHash("0xf2ee15ea639b73fa3db9b34a245bdfa015c260c598b211bf05a1ecc4b3e3b4f2"),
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
			txs:             []*types.Transaction{types.NewTransaction(0, common.Address{1}, big.NewInt(2), 3, big.NewInt(4), []byte{5})},
			receipts:        []*types.Receipt{{PostState: []byte{7}}},
			extdata:         []byte{8},
			wantExtDataHash: common.HexToHash("0xd33e25809fcaa2b6900567812852539da8559dc8b76a7ce3fc5ddd77e8d19a69"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// Only the ExtDataHash of the header's extra may change.
			wantExtra := GetHeaderExtra(types.CopyHeader(test.header))
			wantExtra.ExtDataHash = test.wantExtDataHash

			block := NewBlock(test.header, test.txs, test.receipts, test.extdata)
			require.Equal(t, wantExtra, GetHeaderExtra(block.Header()), "GetHeaderExtra(NewBlock().Header())")
			require.Equal(t, test.extdata, BlockExtData(block), "BlockExtData(NewBlock())")
			require.Equal(t, test.header.GasLimit, block.GasLimit(), "NewBlock().GasLimit()")
			require.Len(t, block.Transactions(), len(test.txs), "NewBlock().Transactions()")
			for i, tx := range block.Transactions() {
				require.Equalf(t, test.txs[i].Hash(), tx.Hash(), "NewBlock().Transactions()[%d].Hash()", i)
			}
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
