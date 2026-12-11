// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package externalbuilder

import (
	"context"
	"errors"
	"math/big"
	"net/http/httptest"
	"testing"

	"github.com/arr4n/shed/testerr"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/rpc"
	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/vms/evm/cmputils"
)

// sidecar serves [Method] with a fixed response, recording the header it
// receives.
type sidecar struct {
	txs    []hexutil.Bytes
	err    error
	header *types.Header
}

func (s *sidecar) ProposeTxs(_ context.Context, hdr *types.Header) ([]hexutil.Bytes, error) {
	s.header = hdr
	return s.txs, s.err
}

func TestProposeTxs(t *testing.T) {
	txs := []*types.Transaction{
		types.NewTx(&types.LegacyTx{Nonce: 1, To: &common.Address{2}, Gas: 21_000}),
		types.NewTx(&types.DynamicFeeTx{Nonce: 2, To: &common.Address{3}, Gas: 21_000}),
	}
	encoded := make([]hexutil.Bytes, len(txs))
	for i, tx := range txs {
		b, err := tx.MarshalBinary()
		require.NoErrorf(t, err, "%T.MarshalBinary()", tx)
		encoded[i] = b
	}
	const errMsg = "uh oh"

	tests := []struct {
		name    string
		stub    *sidecar
		want    []*types.Transaction
		wantErr testerr.Want
	}{
		{
			name: "no_transactions",
			stub: &sidecar{},
		},
		{
			name: "transactions",
			stub: &sidecar{txs: encoded},
			want: txs,
		},
		{
			name: "sidecar_error",
			stub: &sidecar{err: errors.New(errMsg)},
			wantErr: testerr.As[rpc.Error](func(got rpc.Error) string {
				if got.Error() != errMsg {
					return errMsg
				}
				return ""
			}),
		},
		{
			name:    "invalid_response",
			stub:    &sidecar{txs: []hexutil.Bytes{{}}},
			wantErr: testerr.Is(errUndecodableTx),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()

			srv := rpc.NewServer()
			require.NoErrorf(t, srv.RegisterName("builder", tt.stub), "%T.RegisterName()", srv)
			httpSrv := httptest.NewServer(srv)
			t.Cleanup(func() {
				httpSrv.Close()
				srv.Stop()
			})

			c, err := Dial(ctx, httpSrv.URL)
			require.NoError(t, err, "Dial()")
			t.Cleanup(c.Close)

			hdr := &types.Header{
				ParentHash: common.Hash{1},
				Number:     big.NewInt(7),
				Difficulty: big.NewInt(1),
				GasLimit:   15_000_000,
				BaseFee:    big.NewInt(25),
			}
			got, err := c.ProposeTxs(ctx, hdr)
			if diff := testerr.Diff(err, tt.wantErr); diff != "" {
				t.Errorf("%T.ProposeTxs() %s", c, diff)
			}
			nilIsEmpty := cmp.Options{
				cmputils.NilSlicesAreEmpty[[]byte](),
				cmputils.NilSlicesAreEmpty[[]*types.Transaction](),
			}
			if diff := cmp.Diff(tt.want, got, cmputils.TransactionsByHash(), nilIsEmpty); diff != "" {
				t.Errorf("%T.ProposeTxs() diff (-want +got):\n%s", c, diff)
			}
			if diff := cmp.Diff(hdr, tt.stub.header, cmputils.Headers(), nilIsEmpty); diff != "" {
				t.Errorf("External builder received unexpected %T (-want +got):\n%s", hdr, diff)
			}
		})
	}
}
