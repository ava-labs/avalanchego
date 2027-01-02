// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/snowtest"
)

var pChainHeight = uint64(1)

// TestVerifyTwice tests that a block the same vmBlock will only
// have its Verify method called once, even if Verify is called multiple times.
func TestVerifyTwice(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	b := newTestBlock(newBlockConfig{
		prev: genesis,
	})

	// Verify the block for the first time
	err := b.Verify(ctx, pChainHeight)
	require.NoError(t, err)

	// Attempt to verify the block again
	b.Block.(*wrappedBlock).VerifyV = errors.New("should not be called again")
	err = b.Verify(ctx, pChainHeight)
	require.NoError(t, err)
}

// TestVerifyGenesis tests that a block with a sequence number of 0 cannot be verified.
func TestVerifyGenesis(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	err := genesis.Verify(ctx, pChainHeight)
	require.ErrorIs(t, err, errGenesisVerification)
}

func TestVerify(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	b := newTestBlock(newBlockConfig{
		prev: genesis,
	})
	preferenceSet := false
	b.Block.(*wrappedBlock).vm.SetPreferenceF = func(_ context.Context, _ ids.ID) error {
		preferenceSet = true
		return nil
	}

	require.NoError(t, b.Verify(ctx, pChainHeight))
	require.True(t, preferenceSet)
}

// TestVerifyParentAccepted tests that a block, whose parent has been verified
// and indexed, can also be verified and indexed successfully.
func TestVerifyParentAccepted(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	seq1Block := newTestBlock(newBlockConfig{
		prev: genesis,
	})
	seq2Block := newTestBlock(newBlockConfig{
		prev: seq1Block,
	})

	err := seq1Block.Verify(ctx, pChainHeight)
	require.NoError(t, err)
	require.NoError(t, seq1Block.blockTracker.indexBlock(ctx, seq1Block.Block))
	require.Equal(t, snowtest.Accepted, seq1Block.Block.(*wrappedBlock).Decidable.Status)

	// Verify the second block with the first block as its parent
	err = seq2Block.Verify(ctx, pChainHeight)
	require.NoError(t, err)
	require.NoError(t, seq2Block.blockTracker.indexBlock(ctx, seq2Block.Block))
	require.Equal(t, snowtest.Accepted, seq2Block.Block.(*wrappedBlock).Decidable.Status)

	// ensure tracker cleans up the block
	_, exists := genesis.blockTracker.tree.Get(seq1Block.Block)
	require.False(t, exists)
}

func TestVerifyBlockRejectsSiblings(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	// genesisChild0 and genesisChild1 are siblings, both children of genesis.
	// This can happen if we verify a block for round 1, but the network
	// notarizes the dummy block. Then we will verify a sibling block for round
	// 2 and must reject the round 1 block.
	genesisChild0 := newTestBlock(newBlockConfig{
		prev: genesis,
	})
	genesisChild1 := newTestBlock(newBlockConfig{
		prev: genesis,
	})

	// Verify the second block with the first block as its parent
	err := genesisChild0.Verify(ctx, pChainHeight)
	require.NoError(t, err)
	err = genesisChild1.Verify(ctx, pChainHeight)
	require.NoError(t, err)

	// When the we index the second block, the first block should be rejected
	require.NoError(t, genesis.blockTracker.indexBlock(ctx, genesisChild1.Block))
	require.Equal(t, snowtest.Rejected, genesisChild0.Block.(*wrappedBlock).Decidable.Status)
	require.Equal(t, snowtest.Accepted, genesisChild1.Block.(*wrappedBlock).Decidable.Status)
}

func TestIndexBlockDigestNotFound(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})

	unverified := newTestBlock(newBlockConfig{
		prev: genesis,
	})
	err := genesis.blockTracker.indexBlock(ctx, unverified.Block)
	require.ErrorIs(t, err, errDigestNotFound)
}

// newDuplicateBlock returns a separate instance of [b]'s inner block, as if
// the same block bytes were parsed again.
func newDuplicateBlock(b *Block) *Block {
	original := b.Block.(*wrappedBlock)
	innerCopy := *original.Block
	return newBlock(&wrappedBlock{
		Block: &innerCopy,
		vm:    original.vm,
	}, b.blockTracker)
}

// TestIndexDuplicateAcceptsVerifiedBlock tests that indexing a block accepts
// the instance that was verified, rather than the instance being indexed.
func TestIndexDuplicateAcceptsVerifiedBlock(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	verified := newTestBlock(newBlockConfig{
		prev: genesis,
	})
	require.NoError(t, verified.Verify(ctx, pChainHeight))

	duplicate := newDuplicateBlock(verified)
	require.NoError(t, verified.blockTracker.indexBlock(ctx, duplicate.Block))

	require.Equal(t, snowtest.Accepted, verified.Block.(*wrappedBlock).Decidable.Status)
	require.Equal(t, snowtest.Undecided, duplicate.Block.(*wrappedBlock).Decidable.Status)
}

// TestReverifyDuplicateAcceptsVerifiedBlock tests that if there are two instances
// of the same block, the one that was verified is accepted, even if the other
// instance is the one being indexed.
func TestReverifyDuplicateAcceptsVerifiedBlock(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	verified := newTestBlock(newBlockConfig{
		prev: genesis,
	})
	require.NoError(t, verified.Verify(ctx, pChainHeight))

	// The duplicate is not verified, since an equivalent block was already verified.
	duplicate := newDuplicateBlock(verified)
	duplicate.Block.(*wrappedBlock).VerifyV = errors.New("should not be called")
	require.NoError(t, duplicate.Verify(ctx, pChainHeight))

	require.NoError(t, duplicate.blockTracker.indexBlock(ctx, duplicate.Block))

	require.Equal(t, snowtest.Accepted, verified.Block.(*wrappedBlock).Decidable.Status)
	require.Equal(t, snowtest.Undecided, duplicate.Block.(*wrappedBlock).Decidable.Status)
}

// TestVerifyDecidedHeight tests that blocks aren't verified once a block was
// accepted at their height, since they could never be accepted or rejected.
func TestVerifyDecidedHeight(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	accepted := newTestBlock(newBlockConfig{
		prev: genesis,
	})
	lateSibling := newTestBlock(newBlockConfig{
		prev: genesis,
	})
	require.NoError(t, accepted.Verify(ctx, pChainHeight))
	require.NoError(t, genesis.blockTracker.indexBlock(ctx, accepted.Block))

	for _, b := range []*Block{accepted, lateSibling} {
		require.ErrorIs(t, b.Verify(ctx, pChainHeight), errHeightAlreadyDecided)
		_, tracked := genesis.blockTracker.tree.Get(b.Block)
		require.False(t, tracked)
	}

	child := newTestBlock(newBlockConfig{
		prev: accepted,
	})
	require.NoError(t, child.Verify(ctx, pChainHeight))
}
