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

// TestVerifyPrevNotFound attempts to verify a block with a prev digest that is not valid.
func TestVerifyPrevNotFound(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	b := newTestBlock(newBlockConfig{
		prev: genesis,
	})

	b.Block.(*wrappedBlock).ParentV = ids.GenerateTestID()
	err := b.Verify(ctx, pChainHeight)
	require.ErrorIs(t, err, errDigestNotFound)
}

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
	require.NoError(t, seq1Block.blockTracker.indexBlock(ctx, seq1Block.Digest()))
	require.Equal(t, snowtest.Accepted, seq1Block.Block.(*wrappedBlock).Decidable.Status)

	// Verify the second block with the first block as its parent
	err = seq2Block.Verify(ctx, pChainHeight)
	require.NoError(t, err)
	require.NoError(t, seq2Block.blockTracker.indexBlock(ctx, seq2Block.Digest()))
	require.Equal(t, snowtest.Accepted, seq2Block.Block.(*wrappedBlock).Decidable.Status)

	// ensure tracker cleans up the block
	require.NotContains(t, genesis.blockTracker.simplexDigestsToBlock, ids.ID(seq1Block.Digest()))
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
	require.NoError(t, genesis.blockTracker.indexBlock(ctx, genesisChild1.Digest()))
	require.Equal(t, snowtest.Rejected, genesisChild0.Block.(*wrappedBlock).Decidable.Status)
	require.Equal(t, snowtest.Accepted, genesisChild1.Block.(*wrappedBlock).Decidable.Status)

	_, exists := genesis.blockTracker.getBlockByDigest(genesis.Digest())
	require.False(t, exists)
}

func TestVerifyInnerBlockBreaksHashChain(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})
	b := newTestBlock(newBlockConfig{
		prev: genesis,
	})

	// This block does not extend the genesis, however it has a valid previous
	// digest.
	b.Block.(*wrappedBlock).ParentV[0]++

	err := b.Verify(ctx, pChainHeight)
	require.ErrorIs(t, err, errMismatchedPrevDigest)
}

func TestIndexBlockDigestNotFound(t *testing.T) {
	ctx := t.Context()

	genesis := newTestBlock(newBlockConfig{})

	unknownDigest := ids.GenerateTestID()
	err := genesis.blockTracker.indexBlock(ctx, unknownDigest)
	require.ErrorIs(t, err, errDigestNotFound)
}
