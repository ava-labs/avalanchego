// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/logging"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
)

var _ metadata.BlockBuilder = (*blockBuilder)(nil)

// blockBuilder builds blocks from the underlying VM on behalf of Simplex.
type blockBuilder struct {
	log          logging.Logger
	vm           block.ChainVM
	blockTracker *blockTracker
}

func newBlockBuilder(log logging.Logger, vm block.ChainVM, blockTracker *blockTracker) blockBuilder {
	return blockBuilder{
		log:          log,
		vm:           vm,
		blockTracker: blockTracker,
	}
}

const (
	maxBackoff  = 5 * time.Second
	initBackoff = 10 * time.Millisecond
)

// BuildBlock continuously tries to build a block on top of [prevVMBlockDigest] until the context is cancelled. If there are no blocks to be built, it will wait for an event from the VM.
// It returns an error if the context was cancelled, otherwise it returns the verified block.
func (b *blockBuilder) BuildBlock(ctx context.Context, pChainHeight uint64, prevVMBlockDigest common.Digest) (common.VMBlock, error) {
	parentID := ids.ID(prevVMBlockDigest)
	for curWait := initBackoff; ; curWait = backoff(ctx, curWait) {
		if err := ctx.Err(); err != nil {
			b.log.Debug("Context cancelled, stopping block building", zap.Error(err))
			return nil, err
		}

		// We SetPreference before building a block to ensure the VM builds off prevVMBlockDigest.
		// Otherwise we may be building off a preference of a timed out block.
		if err := b.vm.SetPreference(ctx, parentID); err != nil {
			b.log.Warn("Error setting preference", zap.Error(err))
			continue
		}

		err := b.waitForPendingBlock(ctx)
		if err != nil {
			b.log.Debug("Error waiting for incoming block", zap.Error(err))
			continue
		}

		vmBlock, err := b.vm.BuildBlock(ctx)
		if err != nil {
			b.log.Info("Error building block", zap.Error(err))
			continue
		}
		if vmBlock.Parent() != parentID {
			b.log.Info("Built block on unexpected parent",
				zap.Stringer("expected", parentID),
				zap.Stringer("got", vmBlock.Parent()),
			)
			continue
		}

		simplexBlock := newBlock(vmBlock, b.blockTracker)
		curWait = initBackoff // Reset backoff after a successful block build
		err = simplexBlock.Verify(ctx, pChainHeight)
		if err != nil {
			b.log.Warn("Error verifying block we built ourselves", zap.Error(err))
			continue
		}

		return simplexBlock, nil
	}
}

// WaitForPendingBlock blocks until a new block is ready to be built from the VM, or until the
// context is cancelled.
func (b *blockBuilder) WaitForPendingBlock(ctx context.Context) {
	err := b.waitForPendingBlock(ctx)
	if err != nil {
		b.log.Debug("Error waiting for incoming block", zap.Error(err))
	}
}

func (b *blockBuilder) waitForPendingBlock(ctx context.Context) error {
	for curBackoff := initBackoff; ; curBackoff = backoff(ctx, curBackoff) {
		msg, err := b.vm.WaitForEvent(ctx)
		if err != nil {
			return err
		}
		if msg == snowcommon.PendingTxs {
			return nil
		}
		b.log.Warn("Received unexpected message", zap.Stringer("message", msg))
	}
}

// backoff waits for `backoff` duration before returning the next backoff duration.
// It doubles the backoff duration each time it is called, up to a maximum of `maxBackoff`.
func backoff(ctx context.Context, backoff time.Duration) time.Duration {
	select {
	case <-ctx.Done():
		return 0
	case <-time.After(backoff):
	}

	return min(maxBackoff, 2*backoff) // exponential backoff
}
