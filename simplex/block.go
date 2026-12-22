// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

//go:generate go tool canoto $GOFILE

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/hashing"
	"github.com/ava-labs/avalanchego/utils/tree"
)

var (
	_                         common.VMBlock = (*Block)(nil)
	errDigestNotFound                        = errors.New("digest not found in block tracker")
	errGenesisVerification                   = errors.New("genesis block should not be verified")
	errFailedToParseMetadata                 = errors.New("failed to parse protocol metadata")
	errFailedToParseBlacklist                = errors.New("failed to parse blacklist")
)

type Block struct {
	snowman.Block

	blockTracker *blockTracker
}

func newBlock(vmBlock snowman.Block, blockTracker *blockTracker) *Block {
	return &Block{
		Block:        vmBlock,
		blockTracker: blockTracker,
	}
}

func (b *Block) Digest() [32]byte {
	return b.ID()
}

// Verify verifies the block.
// TODO: use VerifyWithContext to properly verify this Block with the pChainHeight
func (b *Block) Verify(ctx context.Context, _pChainHeight uint64) error {
	if b.Height() == 0 {
		return errGenesisVerification
	}

	if err := b.blockTracker.verifyAndTrackBlock(ctx, b); err != nil {
		return fmt.Errorf("failed to verify block: %w", err)
	}

	return nil
}

func computeDigest(bytes []byte) common.Digest {
	return hashing.ComputeHash256Array(bytes)
}

// blockTracker is used to ensure that blocks are properly rejected, if competing blocks are accepted.
type blockTracker struct {
	lock sync.Mutex

	// tracks the verified inner blocks, and handles their acceptance and rejection
	tree tree.Tree

	vm block.ChainVM
}

func newBlockTracker(vm block.ChainVM) *blockTracker {
	return &blockTracker{
		tree: tree.New(),
		vm:   vm,
	}
}

// verifyAndTrackBlock verifies the block, sets it as the VM's preference, and tracks it in the block tracker.
// If the block is already verified, it does nothing.
func (bt *blockTracker) verifyAndTrackBlock(ctx context.Context, block *Block) error {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	// check if the block is already verified
	if _, exists := bt.tree.Get(block.Block); exists {
		return nil
	}

	if err := block.Block.Verify(ctx); err != nil {
		return fmt.Errorf("failed to verify block: %w", err)
	}

	if err := bt.vm.SetPreference(ctx, block.ID()); err != nil {
		return fmt.Errorf("failed to set preference: %w", err)
	}

	// track the block
	bt.tree.Add(block.Block)
	return nil
}

// indexBlock accepts the verified block equivalent to [blk], and rejects all competing blocks.
func (bt *blockTracker) indexBlock(ctx context.Context, blk snowman.Block) error {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	// [blk] may be a separate instance of the block stored in the tree, so we
	// accept the stored instance, since that is the one that was verified.
	verifiedBlk, exists := bt.tree.Get(blk)
	if !exists {
		return fmt.Errorf("%w: %s", errDigestNotFound, blk.ID())
	}

	// notify the VM that we are accepting this block, and reject all competing blocks
	return bt.tree.Accept(ctx, verifiedBlk)
}
