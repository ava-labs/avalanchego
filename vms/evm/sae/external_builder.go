// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"context"
	"errors"
	"time"

	"github.com/ava-labs/libevm/core/types"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/worstcase"
)

// DefaultExternalBuilderTimeout is used when [Config.ExternalBuilderTimeout]
// is not positive.
const DefaultExternalBuilderTimeout = 200 * time.Millisecond

var errBlockByteBudget = errors.New("block byte budget exceeded")

// An ExternalBuilder proposes the leading transactions of blocks built by this
// node, typically by delegating to a block-building process running outside of
// the node.
//
// A proposal can only choose which valid transactions a block starts with, and
// their order. Proposed transactions are subject to the same worst-case
// validation as those from the mempool, so an ExternalBuilder can not cause the
// node to build an invalid block. Proposals are all-or-nothing: if any proposed
// transaction can not be included, or the proposal is not returned in time,
// the node builds the block from its mempool alone.
//
// Only blocks built by this node consult the ExternalBuilder. Verification of
// blocks, including those built by this node, is unaffected.
type ExternalBuilder interface {
	// Prepare describes the block that the node would build if it built one
	// now, with the same fields set as the header passed to ProposeTxs. It is
	// called whenever the preferred block changes, so that the builder can
	// start working before the node builds. It MUST NOT block. The header MAY
	// be modified.
	Prepare(header *types.Header)
	// ProposeTxs returns the transactions to place, in order, at the start of
	// the block being built with the provided header. The header's
	// [types.Header.GasLimit] and [types.Header.BaseFee] are the worst-case
	// values against which the transactions will be validated, and its
	// [types.Header.Root] is the post-execution state root of the last block
	// that it settles. The context's deadline is when the node stops waiting.
	// The header MAY be modified.
	ProposeTxs(ctx context.Context, header *types.Header) ([]*types.Transaction, error)
	// Ready returns a channel that receives a value when the builder has
	// transactions to propose for the last prepared block, so that the node
	// builds a block even if its mempool is empty.
	Ready() <-chan struct{}
}

const (
	// prepareRetryInterval is how often a block that could not be prepared is
	// tried again, typically because building on its parent now would be
	// before the minimum block delay.
	prepareRetryInterval = 100 * time.Millisecond
	// prepareAttempts bounds the attempts to prepare a block on a parent.
	prepareAttempts = 100
)

// preparer calls prepare from a single goroutine for the last block passed to
// [preparer.set], so that [VM.SetPreference] doesn't wait for the worst-case
// state and blocks are prepared in order. A failed call is retried every
// retryEvery, up to attempts times, until another block is set.
type preparer struct {
	next   chan *blocks.Block
	cancel context.CancelFunc
	done   chan struct{}
}

func startPreparer(prepare func(parent *blocks.Block) error, retryEvery time.Duration, attempts int) *preparer {
	ctx, cancel := context.WithCancel(context.Background())
	p := &preparer{
		next:   make(chan *blocks.Block, 1),
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go func() {
		defer close(p.done)
		var (
			parent *blocks.Block
			left   int
			retry  <-chan time.Time // nil unless retrying
		)
		for {
			select {
			case <-ctx.Done():
				return
			case parent = <-p.next:
				left = attempts
			case <-retry:
			}
			retry = nil
			left--
			if err := prepare(parent); err != nil && left > 0 {
				retry = time.After(retryEvery)
			}
		}
	}()
	return p
}

// set replaces the block waiting to be prepared, if any, with parent.
func (p *preparer) set(parent *blocks.Block) {
	for {
		select {
		case p.next <- parent:
			return
		default:
		}
		select {
		case <-p.next:
		default:
		}
	}
}

// Close stops the preparer, waiting for any call to [blockBuilder.prepare] to
// return.
func (p *preparer) Close() error {
	p.cancel()
	<-p.done
	return nil
}

// proposedTxs applies the transactions proposed by external, which MAY be nil,
// to state, which MUST have started the block with header hdr. It returns them
// and their total size in bytes.
//
// If any of them can not be included, none are: state is left unchanged and
// nil is returned.
func (b *blockBuilderG[_]) proposedTxs(
	ctx context.Context,
	external ExternalBuilder,
	hdr *types.Header,
	state *worstcase.State,
	byteBudget uint64,
	log logging.Logger,
) (txs []*types.Transaction, bytes uint64) {
	if external == nil {
		return nil, 0
	}
	timeout := b.externalTimeout
	if timeout <= 0 {
		timeout = DefaultExternalBuilderTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	txs, err := external.ProposeTxs(ctx, types.CopyHeader(hdr))
	if err != nil {
		log.Warn("External builder failed to propose transactions",
			zap.Error(err),
		)
		return nil, 0
	}

	snap := state.Snapshot()
	for i, tx := range txs {
		bytes += tx.Size()
		err := errBlockByteBudget
		if bytes <= byteBudget {
			err = state.ApplyTx(tx)
		}
		if err != nil {
			state.Revert(snap)
			log.Warn("Building block without external proposal",
				zap.Int("tx_index", i),
				zap.Stringer("tx_hash", tx.Hash()),
				zap.Error(err),
			)
			return nil, 0
		}
	}
	return txs, bytes
}
