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
	_ common.BlockDeserializer = (*blockDeserializer)(nil)
	_ common.Block             = (*Block)(nil)
	_ common.VerifiedBlock     = (*Block)(nil)

	errDigestNotFound         = errors.New("digest not found in block tracker")
	errMismatchedPrevDigest   = errors.New("prev digest does not match block parent")
	errGenesisVerification    = errors.New("genesis block should not be verified")
	errFailedToParseMetadata  = errors.New("failed to parse protocol metadata")
	errFailedToParseBlacklist = errors.New("failed to parse blacklist")
)

type Block struct {
	digest common.Digest

	// size is used to cache the length of the block bytes
	size int

	// metadata contains protocol metadata for the block
	metadata common.ProtocolMetadata

	// the parsed block
	vmBlock snowman.Block

	blockTracker *blockTracker

	blacklist common.Blacklist
}

func newBlock(metadata common.ProtocolMetadata, blacklist common.Blacklist, vmBlock snowman.Block, blockTracker *blockTracker) *Block {
	block := &Block{
		metadata:     metadata,
		vmBlock:      vmBlock,
		blockTracker: blockTracker,
		blacklist:    blacklist,
	}
	bytes := block.Bytes()
	block.digest = computeDigest(bytes)
	block.size = len(bytes)
	return block
}

// CanotoSimplexBlock is the Canoto representation of a block
type canotoSimplexBlock struct {
	Metadata   []byte `canoto:"bytes,1"`
	InnerBlock []byte `canoto:"bytes,2"`
	Blacklist  []byte `canoto:"bytes,3"`

	canotoData canotoData_canotoSimplexBlock
}

// BlockHeader returns the block header for the block.
func (b *Block) BlockHeader() common.BlockHeader {
	return common.BlockHeader{
		ProtocolMetadata: b.metadata,
		Digest:           b.digest,
	}
}

// Bytes returns the serialized bytes of the block.
func (b *Block) Bytes() []byte {
	cBlock := &canotoSimplexBlock{
		Metadata:   b.metadata.Bytes(),
		InnerBlock: b.vmBlock.Bytes(),
		Blacklist:  b.blacklist.Bytes(),
	}

	return cBlock.MarshalCanoto()
}

func (b *Block) Blacklist() common.Blacklist {
	return b.blacklist
}

// Size returns the number of bytes in the encoding of the block.
func (b *Block) Size() int {
	return b.size
}

// SealingBlockInfo returns the sealing block info of the block.
func (*Block) SealingBlockInfo() *common.SealingBlockInfo {
	// TODO: implement
	return nil
}

// Verify verifies the block.
func (b *Block) Verify(ctx context.Context, _ ...common.VerifyOptions) (common.VerifiedBlock, error) {
	// we should not verify the genesis block
	if b.metadata.Seq == 0 {
		return nil, errGenesisVerification
	}

	if err := b.verifyParentMatchesPrevBlock(); err != nil {
		return nil, err
	}

	if err := b.blockTracker.verifyAndTrackBlock(ctx, b); err != nil {
		return nil, fmt.Errorf("failed to verify block: %w", err)
	}

	return b, nil
}

// verifyParentMatchesPrevBlock verifies that the previous block referenced in the current block's metadata
// matches the parent of the current block's vmBlock.
func (b *Block) verifyParentMatchesPrevBlock() error {
	prevBlock, ok := b.blockTracker.getBlockByDigest(b.metadata.Prev)
	if !ok {
		return fmt.Errorf("%w: %s", errDigestNotFound, b.metadata.Prev)
	}

	if b.vmBlock.Parent() != prevBlock.vmBlock.ID() {
		return fmt.Errorf("%w: parentID %s, prevID %s", errMismatchedPrevDigest, b.vmBlock.Parent(), prevBlock.vmBlock.ID())
	}

	return nil
}

func computeDigest(bytes []byte) common.Digest {
	return hashing.ComputeHash256Array(bytes)
}

type blockDeserializer struct {
	parser       block.Parser
	blockTracker *blockTracker
}

func (d *blockDeserializer) DeserializeBlock(ctx context.Context, bytes []byte) (common.Block, error) {
	var canotoBlock canotoSimplexBlock

	if err := canotoBlock.UnmarshalCanoto(bytes); err != nil {
		return nil, fmt.Errorf("failed to unmarshal block: %w", err)
	}

	md, err := common.ProtocolMetadataFromBytes(canotoBlock.Metadata)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errFailedToParseMetadata, err)
	}

	vmblock, err := d.parser.ParseBlock(ctx, canotoBlock.InnerBlock)
	if err != nil {
		return nil, err
	}

	var blacklist common.Blacklist
	err = blacklist.FromBytes(canotoBlock.Blacklist)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errFailedToParseBlacklist, err)
	}

	return newBlock(*md, blacklist, vmblock, d.blockTracker), nil
}

// blockTracker is used to ensure that blocks are properly rejected, if competing blocks are accepted.
type blockTracker struct {
	lock sync.Mutex

	// tracks the simplex digests to the blocks that have been verified
	simplexDigestsToBlock map[common.Digest]*Block

	// handles block acceptance and rejection of inner blocks
	tree tree.Tree

	vm block.ChainVM
}

func newBlockTracker(vm block.ChainVM) *blockTracker {
	return &blockTracker{
		tree:                  tree.New(),
		simplexDigestsToBlock: make(map[common.Digest]*Block),
		vm:                    vm,
	}
}

// init sets the latest block in the tracker.
// This should only be called once, with the genesis or latest block.
func (bt *blockTracker) init(latestBlock *Block) {
	bt.simplexDigestsToBlock[latestBlock.digest] = latestBlock
}

func (bt *blockTracker) getBlockByDigest(digest common.Digest) (*Block, bool) {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	block, exists := bt.simplexDigestsToBlock[digest]
	return block, exists
}

// verifyAndTrackBlock verifies the block, sets it as the VM's preference, and tracks it in the block tracker.
// If the block is already verified, it does nothing.
func (bt *blockTracker) verifyAndTrackBlock(ctx context.Context, block *Block) error {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	// check if the block is already verified
	if _, exists := bt.tree.Get(block.vmBlock); exists {
		bt.simplexDigestsToBlock[block.digest] = block
		return nil
	}

	if err := block.vmBlock.Verify(ctx); err != nil {
		return fmt.Errorf("failed to verify block: %w", err)
	}

	if err := bt.vm.SetPreference(ctx, block.vmBlock.ID()); err != nil {
		return fmt.Errorf("failed to set preference: %w", err)
	}

	// track the block
	bt.simplexDigestsToBlock[block.digest] = block
	bt.tree.Add(block.vmBlock)
	return nil
}

// indexBlock calls accept on the block with the given digest, and reject on competing blocks.
func (bt *blockTracker) indexBlock(ctx context.Context, digest common.Digest) error {
	bt.lock.Lock()
	defer bt.lock.Unlock()

	bd, exists := bt.simplexDigestsToBlock[digest]
	if !exists {
		return fmt.Errorf("%w: %s", errDigestNotFound, digest)
	}

	// removes all digests with a lower seq
	for d, block := range bt.simplexDigestsToBlock {
		if block.metadata.Seq < bd.metadata.Seq {
			delete(bt.simplexDigestsToBlock, d)
		}
	}

	// notify the VM that we are accepting this block, and reject all competing blocks
	return bt.tree.Accept(ctx, bd.vmBlock)
}
