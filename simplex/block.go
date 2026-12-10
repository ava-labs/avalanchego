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
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/hashing"
	"github.com/ava-labs/avalanchego/utils/tree"
)

var (
	_                         common.VMBlock = (*Block)(nil)
	errDigestNotFound                        = errors.New("digest not found in block tracker")
	errMismatchedPrevDigest                  = errors.New("prev digest does not match block parent")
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
func (b *Block) Verify(ctx context.Context, _pChainHeight uint64) error {
	if err := b.verifyParentMatchesPrevBlock(); err != nil {
		return err
	}

	if err := b.blockTracker.verifyAndTrackBlock(ctx, b); err != nil {
		return fmt.Errorf("failed to verify block: %w", err)
	}

	return nil
}

// verifyParentMatchesPrevBlock verifies that the previous block referenced in the current block's metadata
// matches the parent of the current block's vmBlock.
func (b *Block) verifyParentMatchesPrevBlock() error {
	prevBlock, ok := b.blockTracker.getBlockByDigest(b.Parent())
	if !ok {
		return fmt.Errorf("%w: %s", errDigestNotFound, b.Parent())
	}

	if b.Parent() != prevBlock.ID() {
		return fmt.Errorf("%w: parentID %s, prevID %s", errMismatchedPrevDigest, b.Parent(), prevBlock.ID())
	}

	return nil
}

func computeDigest(bytes []byte) common.Digest {
	return hashing.ComputeHash256Array(bytes)
}

// blockTracker is used to ensure that blocks are properly rejected, if competing blocks are accepted.
type blockTracker struct {
	lock sync.Mutex

	// tracks the simplex digests to the blocks that have been verified
	simplexDigestsToBlock map[ids.ID]*Block

	// handles block acceptance and rejection of inner blocks
	tree tree.Tree

	vm block.ChainVM
}

func newBlockTracker(vm block.ChainVM) *blockTracker {
	return &blockTracker{
		tree:                  tree.New(),
		simplexDigestsToBlock: make(map[ids.ID]*Block),
		vm:                    vm,
	}
}

// init sets the latest block in the tracker.
// This should only be called once, with the genesis or latest block.
func (bt *blockTracker) init(latestBlock *Block) {
	bt.simplexDigestsToBlock[latestBlock.ID()] = latestBlock
}

func (bt *blockTracker) getBlockByDigest(id ids.ID) (*Block, bool) {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	block, exists := bt.simplexDigestsToBlock[id]
	return block, exists
}

// verifyAndTrackBlock verifies the block, sets it as the VM's preference, and tracks it in the block tracker.
// If the block is already verified, it does nothing.
func (bt *blockTracker) verifyAndTrackBlock(ctx context.Context, block *Block) error {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	// check if the block is already verified
	if _, exists := bt.tree.Get(block.Block); exists {
		bt.simplexDigestsToBlock[block.ID()] = block
		return nil
	}

	if err := block.Block.Verify(ctx); err != nil {
		return fmt.Errorf("failed to verify block: %w", err)
	}

	if err := bt.vm.SetPreference(ctx, block.ID()); err != nil {
		return fmt.Errorf("failed to set preference: %w", err)
	}

	// track the block
	bt.simplexDigestsToBlock[block.ID()] = block
	bt.tree.Add(block.Block)
	return nil
}

// indexBlock calls accept on the block with the given block id, and reject on competing blocks.
func (bt *blockTracker) indexBlock(ctx context.Context, id ids.ID) error {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	bd, exists := bt.simplexDigestsToBlock[id]
	if !exists {
		return fmt.Errorf("%w: %s", errDigestNotFound, id)
	}

	// removes all digests with a lower seq
	for d, block := range bt.simplexDigestsToBlock {
		if block.Height() < bd.Height() {
			delete(bt.simplexDigestsToBlock, d)
		}
	}

	// notify the VM that we are accepting this block, and reject all competing blocks
	return bt.tree.Accept(ctx, bd.Block)
}
