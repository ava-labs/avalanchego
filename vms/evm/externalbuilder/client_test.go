// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package externalbuilder

import (
	"context"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/arr4n/shed/testerr"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/cmputils"

	pb "github.com/ava-labs/avalanchego/proto/pb/blockbuilder"
)

// waitFor bounds how long tests wait for something that is expected to
// happen.
const waitFor = 5 * time.Second

// fakeBuilder passes every stream that a [Client] opens to the test, keeping
// it open until the test ends or calls [fakeBuilder.closeStream].
type fakeBuilder struct {
	pb.UnimplementedBlockBuilderServer
	streams chan pb.BlockBuilder_BuildServer
	closed  chan struct{}
}

func (f *fakeBuilder) Build(s pb.BlockBuilder_BuildServer) error {
	f.streams <- s
	select {
	case <-s.Context().Done():
	case <-f.closed:
	}
	return nil
}

// closeStream ends the stream that is open.
func (f *fakeBuilder) closeStream() {
	f.closed <- struct{}{}
}

// serve starts a fakeBuilder and returns it with its address.
func serve(t *testing.T) (*fakeBuilder, string) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "net.Listen()")
	f := &fakeBuilder{
		streams: make(chan pb.BlockBuilder_BuildServer, 1),
		closed:  make(chan struct{}),
	}
	srv := grpc.NewServer()
	pb.RegisterBlockBuilderServer(srv, f)
	go func() {
		_ = srv.Serve(ln)
	}()
	t.Cleanup(srv.Stop)
	return f, ln.Addr().String()
}

func newClient(t *testing.T, addr string) *Client {
	t.Helper()

	c, err := New(addr, logging.NoLog{})
	require.NoError(t, err, "New()")
	t.Cleanup(c.Close)
	return c
}

func (f *fakeBuilder) nextStream(t *testing.T) pb.BlockBuilder_BuildServer {
	t.Helper()

	select {
	case s := <-f.streams:
		return s
	case <-time.After(waitFor):
		t.Fatal("Client did not open a stream")
		return nil
	}
}

func recv(t *testing.T, s pb.BlockBuilder_BuildServer) *pb.NodeMessage {
	t.Helper()

	msg, err := s.Recv()
	require.NoErrorf(t, err, "%T.Recv()", s)
	return msg
}

// connect returns a stream that c is known to consider open, as it was used
// to send the Prepare for hdr.
func connect(t *testing.T, f *fakeBuilder, c *Client, hdr *types.Header) pb.BlockBuilder_BuildServer {
	t.Helper()

	c.Prepare(hdr)
	s := f.nextStream(t)
	want := &pb.NodeMessage{Message: &pb.NodeMessage_Prepare{Prepare: &pb.Prepare{Header: toProto(hdr)}}}
	if diff := cmp.Diff(want, recv(t, s), protocmp.Transform()); diff != "" {
		t.Fatalf("Prepare received by builder diff (-want +got):\n%s", diff)
	}
	return s
}

func testHeader() *types.Header {
	return &types.Header{
		ParentHash: common.Hash{1},
		Number:     big.NewInt(7),
		Time:       42,
		GasLimit:   15_000_000,
		BaseFee:    big.NewInt(25),
		Root:       common.Hash{2},
	}
}

func testTxs(t *testing.T) ([]*types.Transaction, [][]byte) {
	t.Helper()

	txs := []*types.Transaction{
		types.NewTx(&types.LegacyTx{Nonce: 1, To: &common.Address{2}, Gas: 21_000}),
		types.NewTx(&types.DynamicFeeTx{Nonce: 2, To: &common.Address{3}, Gas: 21_000}),
	}
	encoded := make([][]byte, len(txs))
	for i, tx := range txs {
		b, err := tx.MarshalBinary()
		require.NoErrorf(t, err, "%T.MarshalBinary()", tx)
		encoded[i] = b
	}
	return txs, encoded
}

func proposalMsg(p *pb.Proposal) *pb.BuilderMessage {
	return &pb.BuilderMessage{Message: &pb.BuilderMessage_Proposal{Proposal: p}}
}

func TestProposeTxs(t *testing.T) {
	hdr := testHeader()
	parent := hdr.ParentHash.Bytes()
	txs, encoded := testTxs(t)

	tests := []struct {
		name string
		// proposals are sent by the builder once it receives the request.
		proposals []*pb.Proposal
		want      []*types.Transaction
		wantErr   testerr.Want
	}{
		{
			name:    "no_proposal",
			wantErr: testerr.Is(errNoProposal),
		},
		{
			name:      "final_proposal",
			proposals: []*pb.Proposal{{ParentHash: parent, Txs: encoded, Final: true}},
			want:      txs,
		},
		{
			name: "final_empty_proposal",
			proposals: []*pb.Proposal{
				{ParentHash: parent, Txs: encoded},
				{ParentHash: parent, Final: true},
			},
		},
		{
			name: "latest_proposal_at_deadline",
			proposals: []*pb.Proposal{
				{ParentHash: parent, Txs: encoded[:1]},
				{ParentHash: parent, Txs: encoded},
			},
			want: txs,
		},
		{
			name:      "proposal_for_other_parent",
			proposals: []*pb.Proposal{{ParentHash: common.Hash{3}.Bytes(), Txs: encoded, Final: true}},
			wantErr:   testerr.Is(errNoProposal),
		},
		{
			name:      "undecodable_proposal",
			proposals: []*pb.Proposal{{ParentHash: parent, Txs: [][]byte{{}}, Final: true}},
			wantErr:   testerr.Is(errNoProposal),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, addr := serve(t)
			c := newClient(t, addr)
			s := connect(t, f, c, hdr)

			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			deadline, _ := ctx.Deadline()

			type result struct {
				txs []*types.Transaction
				err error
			}
			done := make(chan result, 1)
			go func() {
				txs, err := c.ProposeTxs(ctx, hdr)
				done <- result{txs, err}
			}()

			want := &pb.NodeMessage{Message: &pb.NodeMessage_Request{Request: &pb.Request{
				Header:   toProto(hdr),
				Deadline: timestamppb.New(deadline),
			}}}
			if diff := cmp.Diff(want, recv(t, s), protocmp.Transform()); diff != "" {
				t.Errorf("Request received by builder diff (-want +got):\n%s", diff)
			}
			for _, p := range tt.proposals {
				require.NoErrorf(t, s.Send(proposalMsg(p)), "%T.Send()", s)
			}

			got := <-done
			if diff := testerr.Diff(got.err, tt.wantErr); diff != "" {
				t.Errorf("%T.ProposeTxs() %s", c, diff)
			}
			nilIsEmpty := cmputils.NilSlicesAreEmpty[[]*types.Transaction]()
			if diff := cmp.Diff(tt.want, got.txs, cmputils.TransactionsByHash(), nilIsEmpty); diff != "" {
				t.Errorf("%T.ProposeTxs() diff (-want +got):\n%s", c, diff)
			}
		})
	}
}

func TestProposeTxsNotConnected(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "net.Listen()")
	addr := ln.Addr().String()
	require.NoError(t, ln.Close(), "Close()") // nothing listens at addr

	c := newClient(t, addr)
	ctx, cancel := context.WithTimeout(t.Context(), waitFor)
	defer cancel()
	_, err = c.ProposeTxs(ctx, testHeader())
	if diff := testerr.Diff(err, testerr.Is(errNotConnected)); diff != "" {
		t.Errorf("%T.ProposeTxs() %s", c, diff)
	}
}

func TestReady(t *testing.T) {
	hdr := testHeader()
	_, encoded := testTxs(t)
	f, addr := serve(t)
	c := newClient(t, addr)
	s := connect(t, f, c, hdr)

	parent := hdr.ParentHash.Bytes()
	send := func(ps ...*pb.Proposal) {
		t.Helper()
		for _, p := range ps {
			require.NoErrorf(t, s.Send(proposalMsg(p)), "%T.Send()", s)
		}
	}
	wantReady := func(want bool) {
		t.Helper()
		if want {
			select {
			case <-c.Ready():
			case <-time.After(waitFor):
				t.Fatalf("%T.Ready() not signalled", c)
			}
			return
		}
		// Proposals are received asynchronously, so there is nothing to
		// wait on to know that one won't signal.
		select {
		case <-c.Ready():
			t.Fatalf("%T.Ready() signalled", c)
		case <-time.After(200 * time.Millisecond):
		}
	}

	// Neither an empty proposal, one for another parent, nor a final one
	// means that the builder has something for the node to build.
	send(
		&pb.Proposal{ParentHash: parent},
		&pb.Proposal{ParentHash: common.Hash{3}.Bytes(), Txs: encoded},
		&pb.Proposal{ParentHash: parent, Txs: encoded, Final: true},
	)
	wantReady(false)

	send(&pb.Proposal{ParentHash: parent, Txs: encoded})
	wantReady(true)

	// Only once per parent.
	send(&pb.Proposal{ParentHash: parent, Txs: encoded})
	wantReady(false)

	// Again for the next prepared block.
	next := testHeader()
	next.ParentHash = common.Hash{5}
	c.Prepare(next)
	recv(t, s)
	send(&pb.Proposal{ParentHash: next.ParentHash.Bytes(), Txs: encoded})
	wantReady(true)
}

func TestReconnect(t *testing.T) {
	hdr := testHeader()
	f, addr := serve(t)
	c := newClient(t, addr)
	connect(t, f, c, hdr)

	// The last Prepare is sent again on the new stream.
	f.closeStream()
	s := f.nextStream(t)
	want := &pb.NodeMessage{Message: &pb.NodeMessage_Prepare{Prepare: &pb.Prepare{Header: toProto(hdr)}}}
	if diff := cmp.Diff(want, recv(t, s), protocmp.Transform()); diff != "" {
		t.Errorf("Prepare received by builder after reconnecting diff (-want +got):\n%s", diff)
	}
}
