// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package tree

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/snow/consensus/snowman/snowmantest"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/snow/snowtest"
)

func TestAcceptSingleBlock(t *testing.T) {
	require := require.New(t)

	tr := New()

	block := snowmantest.BuildChild(snowmantest.Genesis)
	_, contains := tr.Get(block)
	require.False(contains)

	tr.Add(block)

	_, contains = tr.Get(block)
	require.True(contains)

	require.NoError(tr.Accept(t.Context(), block))
	require.Equal(snowtest.Accepted, block.Status)

	_, contains = tr.Get(block)
	require.False(contains)
}

func TestAcceptBlockConflict(t *testing.T) {
	require := require.New(t)

	tr := New()

	blockToAccept := snowmantest.BuildChild(snowmantest.Genesis)
	blockToReject := snowmantest.BuildChild(snowmantest.Genesis)

	// add conflicting blocks
	tr.Add(blockToAccept)
	_, contains := tr.Get(blockToAccept)
	require.True(contains)

	tr.Add(blockToReject)
	_, contains = tr.Get(blockToReject)
	require.True(contains)

	// accept one of them
	require.NoError(tr.Accept(t.Context(), blockToAccept))

	// check their statuses and that they are removed from the tree
	require.Equal(snowtest.Accepted, blockToAccept.Status)
	_, contains = tr.Get(blockToAccept)
	require.False(contains)

	require.Equal(snowtest.Rejected, blockToReject.Status)
	_, contains = tr.Get(blockToReject)
	require.False(contains)
}

func TestAcceptChainConflict(t *testing.T) {
	require := require.New(t)

	tr := New()

	blockToAccept := snowmantest.BuildChild(snowmantest.Genesis)
	blockToReject := snowmantest.BuildChild(snowmantest.Genesis)
	blockToRejectChild := snowmantest.BuildChild(blockToReject)

	// add conflicting blocks.
	tr.Add(blockToAccept)
	_, contains := tr.Get(blockToAccept)
	require.True(contains)

	tr.Add(blockToReject)
	_, contains = tr.Get(blockToReject)
	require.True(contains)

	tr.Add(blockToRejectChild)
	_, contains = tr.Get(blockToRejectChild)
	require.True(contains)

	// accept one of them
	require.NoError(tr.Accept(t.Context(), blockToAccept))

	// check their statuses and whether they are removed from tree
	require.Equal(snowtest.Accepted, blockToAccept.Status)
	_, contains = tr.Get(blockToAccept)
	require.False(contains)

	require.Equal(snowtest.Rejected, blockToReject.Status)
	_, contains = tr.Get(blockToReject)
	require.False(contains)

	require.Equal(snowtest.Rejected, blockToRejectChild.Status)
	_, contains = tr.Get(blockToRejectChild)
	require.False(contains)
}

// countingBlock counts the calls to Verify and VerifyWithContext.
type countingBlock struct {
	*snowmantest.Block

	verifyCalls     int
	verifyCtxCalls  []*block.Context
	shouldVerifyCtx bool
}

func (b *countingBlock) Verify(ctx context.Context) error {
	b.verifyCalls++
	return b.Block.Verify(ctx)
}

func (b *countingBlock) ShouldVerifyWithContext(context.Context) (bool, error) {
	return b.shouldVerifyCtx, nil
}

func (b *countingBlock) VerifyWithContext(_ context.Context, blockCtx *block.Context) error {
	b.verifyCtxCalls = append(b.verifyCtxCalls, blockCtx)
	return b.VerifyV
}

func TestVerifyWithoutContext(t *testing.T) {
	tests := []struct {
		name            string
		blockCtx        *block.Context
		shouldVerifyCtx bool
	}{
		{
			name: "nil context",
		},
		{
			name:     "block does not request context",
			blockCtx: &block.Context{PChainHeight: 1},
		},
		{
			name:            "block requests context but none is provided",
			shouldVerifyCtx: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require := require.New(t)

			tr := New()
			inner := snowmantest.BuildChild(snowmantest.Genesis)
			blk := &countingBlock{Block: inner, shouldVerifyCtx: test.shouldVerifyCtx}

			verifiedBlk, previouslyVerified, err := tr.Verify(t.Context(), blk, test.blockCtx)
			require.NoError(err)
			require.False(previouslyVerified)
			require.Same(blk, verifiedBlk)
			require.Equal(1, blk.verifyCalls)
			require.Empty(blk.verifyCtxCalls)

			_, contains := tr.Get(blk)
			require.True(contains)

			// An equivalent block is not verified again, and the original
			// block is returned in its place.
			duplicate := &countingBlock{Block: inner, shouldVerifyCtx: test.shouldVerifyCtx}
			verifiedBlk, previouslyVerified, err = tr.Verify(t.Context(), duplicate, test.blockCtx)
			require.NoError(err)
			require.True(previouslyVerified)
			require.Same(blk, verifiedBlk)
			require.Equal(1, blk.verifyCalls)
			require.Zero(duplicate.verifyCalls)
		})
	}
}

func TestVerifyWithContext(t *testing.T) {
	require := require.New(t)

	tr := New()
	inner := snowmantest.BuildChild(snowmantest.Genesis)
	blk := &countingBlock{Block: inner, shouldVerifyCtx: true}

	firstCtx := &block.Context{PChainHeight: 1}
	verifiedBlk, previouslyVerified, err := tr.Verify(t.Context(), blk, firstCtx)
	require.NoError(err)
	require.False(previouslyVerified)
	require.Same(blk, verifiedBlk)

	// The block is verified again with the new context, on the original
	// block rather than the equivalent one provided.
	duplicate := &countingBlock{Block: inner, shouldVerifyCtx: true}
	secondCtx := &block.Context{PChainHeight: 2}
	verifiedBlk, previouslyVerified, err = tr.Verify(t.Context(), duplicate, secondCtx)
	require.NoError(err)
	require.True(previouslyVerified)
	require.Same(blk, verifiedBlk)

	require.Zero(blk.verifyCalls)
	require.Equal([]*block.Context{firstCtx, secondCtx}, blk.verifyCtxCalls)
	require.Empty(duplicate.verifyCtxCalls)
}

func TestVerifyFailure(t *testing.T) {
	errTest := errors.New("non-nil error")
	tests := []struct {
		name            string
		shouldVerifyCtx bool
	}{
		{
			name: "without context",
		},
		{
			name:            "with context",
			shouldVerifyCtx: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require := require.New(t)

			tr := New()
			inner := snowmantest.BuildChild(snowmantest.Genesis)
			inner.VerifyV = errTest
			blk := &countingBlock{Block: inner, shouldVerifyCtx: test.shouldVerifyCtx}

			_, previouslyVerified, err := tr.Verify(t.Context(), blk, &block.Context{PChainHeight: 1})
			require.ErrorIs(err, errTest)
			require.False(previouslyVerified)

			// A block that fails verification is not added to the tree.
			_, contains := tr.Get(blk)
			require.False(contains)
		})
	}
}
