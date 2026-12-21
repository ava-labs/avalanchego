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

// Verify verifies the block against the P-chain at [pChainHeight].
func (b *Block) Verify(ctx context.Context, pChainHeight uint64) error {
	if b.Height() == 0 {
		return errGenesisVerification
	}

	if err := b.blockTracker.verifyAndTrackBlock(ctx, b, pChainHeight); err != nil {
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

	// handles verification, acceptance and rejection of inner blocks
	tree tree.Tree

	vm block.ChainVM
}

func newBlockTracker(vm block.ChainVM) *blockTracker {
	return &blockTracker{
		tree: tree.New(),
		vm:   vm,
	}
}

// verifyAndTrackBlock verifies the block against the P-chain at [pChainHeight],
// and on its first successful verification sets it as the VM's preference.
//
// If an equivalent inner block was previously verified, [blk] is updated to
// wrap that inner block, so the tree and the VM always see a single instance.
func (bt *blockTracker) verifyAndTrackBlock(ctx context.Context, blk *Block, pChainHeight uint64) error {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	blockCtx := &block.Context{
		PChainHeight: pChainHeight,
	}
	innerBlk, previouslyVerified, err := bt.tree.Verify(ctx, blk.Block, blockCtx)
	blk.Block = innerBlk
	if err != nil {
		return fmt.Errorf("failed to verify block: %w", err)
	}

	if previouslyVerified {
		return nil
	}
	if err := bt.vm.SetPreference(ctx, blk.ID()); err != nil {
		return fmt.Errorf("failed to set preference: %w", err)
	}
	return nil
}

// indexBlock accepts the verified block equivalent to [blk], and rejects all
// competing blocks.
func (bt *blockTracker) indexBlock(ctx context.Context, blk snowman.Block) error {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	// Accept the instance that was verified, which may differ from [blk].
	verifiedBlk, exists := bt.tree.Get(blk)
	if !exists {
		return fmt.Errorf("%w: %s", errDigestNotFound, blk.ID())
	}

	return bt.tree.Accept(ctx, verifiedBlk)
}
