// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package externalbuilder provides a gRPC client for an external block
// builder, which proposes the leading transactions of blocks built by this
// node. See [sae.ExternalBuilder] and the [pb.BlockBuilderServer] service.
package externalbuilder

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/sae"

	pb "github.com/ava-labs/avalanchego/proto/pb/blockbuilder"
)

const (
	minReconnectDelay = 100 * time.Millisecond
	// maxReconnectDelay bounds the time between attempts to connect, so the
	// stream opens within it once the builder is reachable.
	maxReconnectDelay = 5 * time.Second
	// connectJitter randomizes the delay between attempts to connect by up
	// to this fraction, either way, so it is at most maxConnectBackoff
	// lengthened by connectJitter.
	connectJitter     = 0.2
	maxConnectBackoff = maxReconnectDelay * 5 / 6 // maxReconnectDelay / (1 + connectJitter)
	// sendBuffer is the number of messages that can wait to be sent to the
	// builder. Messages are dropped when it is full.
	sendBuffer = 16
)

var (
	_ sae.ExternalBuilder = (*Client)(nil)

	errUndecodableTx = errors.New("undecodable transaction")
	errNotConnected  = errors.New("not connected to the external block builder")
	errSendQueueFull = errors.New("queue of messages to the external block builder is full")
	errNoProposal    = errors.New("no proposal from the external block builder")
)

// Client is a [sae.ExternalBuilder] backed by a [pb.BlockBuilderServer]. It
// keeps a [pb.BlockBuilderClient.Build] stream open, reopening it whenever it
// fails. While the stream is down, [Client.ProposeTxs] fails immediately so
// that blocks are built from the mempool alone.
type Client struct {
	conn  *grpc.ClientConn
	log   logging.Logger
	send  chan *pb.NodeMessage
	ready chan struct{}

	cancel context.CancelFunc
	done   chan struct{}

	mu        sync.Mutex
	connected bool
	// lastPrepare is sent again whenever the stream is reopened.
	lastPrepare *pb.NodeMessage
	// Proposals are only kept for the parents of the last prepared and the
	// last requested blocks.
	prepared, requested common.Hash
	proposals           map[common.Hash]*proposal
	// readyFor is the parent for which [Client.Ready] was last signalled.
	readyFor common.Hash
	// updated is closed, and replaced, whenever proposals changes.
	updated chan struct{}
}

type proposal struct {
	txs   []*types.Transaction
	final bool
}

// New returns a Client for the external block builder at the gRPC target,
// such as "127.0.0.1:9660" or "unix:///path/to/socket". It doesn't wait for
// the builder to be reachable. [Client.Close] MUST be called.
func New(target string, log logging.Logger) (*Client, error) {
	conn, err := grpc.NewClient(target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		// The default backoff grows to 2 minutes, during which blocks are
		// built without the builder even once it is back.
		grpc.WithConnectParams(grpc.ConnectParams{
			Backoff: backoff.Config{
				BaseDelay:  minReconnectDelay,
				Multiplier: backoff.DefaultConfig.Multiplier,
				Jitter:     connectJitter,
				MaxDelay:   maxConnectBackoff,
			},
			MinConnectTimeout: time.Second,
		}),
	)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{
		conn:      conn,
		log:       log,
		send:      make(chan *pb.NodeMessage, sendBuffer),
		ready:     make(chan struct{}, 1),
		cancel:    cancel,
		done:      make(chan struct{}),
		proposals: make(map[common.Hash]*proposal),
		updated:   make(chan struct{}),
	}
	go c.run(ctx)
	return c, nil
}

// Close stops the Client and closes its connection.
func (c *Client) Close() {
	c.cancel()
	<-c.done
	if err := c.conn.Close(); err != nil {
		c.log.Debug("Closing external block builder connection", zap.Error(err))
	}
}

// Prepare implements [sae.ExternalBuilder].
func (c *Client) Prepare(header *types.Header) {
	msg := &pb.NodeMessage{
		Message: &pb.NodeMessage_Prepare{Prepare: &pb.Prepare{
			Header: toProto(header),
		}},
	}
	c.mu.Lock()
	c.lastPrepare = msg
	c.prepared = header.ParentHash
	c.pruneLocked()
	connected := c.connected
	c.mu.Unlock()

	if !connected {
		return // sent when the stream is opened
	}
	if err := c.enqueue(msg); err != nil {
		c.log.Debug("Not preparing external block builder", zap.Error(err))
	}
}

// ProposeTxs implements [sae.ExternalBuilder]. It returns the first final
// proposal for the header's parent or, if there is none by the context's
// deadline, the latest proposal received.
func (c *Client) ProposeTxs(ctx context.Context, header *types.Header) ([]*types.Transaction, error) {
	req := &pb.Request{Header: toProto(header)}
	if d, ok := ctx.Deadline(); ok {
		req.Deadline = timestamppb.New(d)
	}

	parent := header.ParentHash
	c.mu.Lock()
	connected := c.connected
	c.requested = parent
	c.mu.Unlock()
	if !connected {
		return nil, errNotConnected
	}
	if err := c.enqueue(&pb.NodeMessage{Message: &pb.NodeMessage_Request{Request: req}}); err != nil {
		return nil, err
	}

	for {
		c.mu.Lock()
		p := c.proposals[parent]
		updated := c.updated
		c.mu.Unlock()
		if p != nil && p.final {
			return p.txs, nil
		}

		select {
		case <-updated:
		case <-ctx.Done():
			c.mu.Lock()
			p := c.proposals[parent]
			c.mu.Unlock()
			if p == nil {
				return nil, fmt.Errorf("%w: %w", errNoProposal, context.Cause(ctx))
			}
			return p.txs, nil
		}
	}
}

// Ready implements [sae.ExternalBuilder]. It receives a value when the first
// non-empty, non-final proposal arrives for the last prepared block. Final
// proposals answer [Client.ProposeTxs], so the node is already building, and
// signalling only once per parent stops a proposal that the node rejects from
// making it try to build again and again.
func (c *Client) Ready() <-chan struct{} {
	return c.ready
}

func (c *Client) enqueue(msg *pb.NodeMessage) error {
	select {
	case c.send <- msg:
		return nil
	default:
		return errSendQueueFull
	}
}

// pruneLocked drops proposals for blocks that are neither prepared nor
// requested. c.mu MUST be held.
func (c *Client) pruneLocked() {
	for parent := range c.proposals {
		if parent != c.prepared && parent != c.requested {
			delete(c.proposals, parent)
		}
	}
}

// run keeps the stream open until ctx is cancelled.
func (c *Client) run(ctx context.Context) {
	defer close(c.done)

	builder := pb.NewBlockBuilderClient(c.conn)
	delay := minReconnectDelay
	for {
		opened, err := c.stream(ctx, builder)
		if ctx.Err() != nil {
			return
		}
		if opened {
			delay = minReconnectDelay
			c.log.Warn("External block builder stream closed", zap.Error(err))
		} else {
			c.log.Debug("Could not open external block builder stream", zap.Error(err))
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, maxReconnectDelay)
	}
}

// stream opens a stream and serves it until it fails or ctx is cancelled. It
// reports whether the stream was opened.
func (c *Client) stream(ctx context.Context, builder pb.BlockBuilderClient) (bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Without WaitForReady, the call fails at once while the connection is
	// down, and the stream would only open on a retry after the connection
	// is back, adding the retry's backoff to the connection's.
	stream, err := builder.Build(ctx, grpc.WaitForReady(true))
	if err != nil {
		return false, err
	}

	// Messages queued while disconnected are stale.
	for len(c.send) > 0 {
		<-c.send
	}
	c.mu.Lock()
	c.connected = true
	prepare := c.lastPrepare
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.connected = false
		c.mu.Unlock()
	}()
	c.log.Info("Connected to external block builder")

	if prepare != nil {
		if err := stream.Send(prepare); err != nil {
			return true, err
		}
	}

	recvErr := make(chan error, 1)
	go func() {
		for {
			msg, err := stream.Recv()
			if err != nil {
				recvErr <- err
				return
			}
			c.receive(msg)
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case err := <-recvErr:
			return true, err
		case msg := <-c.send:
			if err := stream.Send(msg); err != nil {
				return true, err
			}
		}
	}
}

func (c *Client) receive(msg *pb.BuilderMessage) {
	p := msg.GetProposal()
	if p == nil {
		return
	}
	parent := common.BytesToHash(p.GetParentHash())
	txs, err := decodeTxs(p.GetTxs())
	if err != nil {
		c.log.Warn("Ignoring external block builder proposal",
			zap.Stringer("parent_hash", parent),
			zap.Error(err),
		)
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if parent != c.prepared && parent != c.requested {
		return
	}
	c.proposals[parent] = &proposal{txs: txs, final: p.GetFinal()}
	close(c.updated)
	c.updated = make(chan struct{})

	if parent == c.prepared && parent != c.readyFor && len(txs) > 0 && !p.GetFinal() {
		c.readyFor = parent
		select {
		case c.ready <- struct{}{}:
		default:
		}
	}
}

func decodeTxs(encoded [][]byte) ([]*types.Transaction, error) {
	txs := make([]*types.Transaction, len(encoded))
	for i, b := range encoded {
		txs[i] = new(types.Transaction)
		if err := txs[i].UnmarshalBinary(b); err != nil {
			return nil, fmt.Errorf("%w %d: %w", errUndecodableTx, i, err)
		}
	}
	return txs, nil
}

func toProto(h *types.Header) *pb.Header {
	p := &pb.Header{
		ParentHash: h.ParentHash.Bytes(),
		Time:       h.Time,
		GasLimit:   h.GasLimit,
		Root:       h.Root.Bytes(),
	}
	if h.Number != nil {
		p.Number = h.Number.Uint64()
	}
	if h.BaseFee != nil {
		p.BaseFee = h.BaseFee.Bytes()
	}
	return p
}
