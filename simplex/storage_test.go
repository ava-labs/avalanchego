// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

func newTestStorage(t *testing.T, config *Config, tracker *blockTracker) *Storage {
	_, verifier, err := NewBLSAuth(config)
	require.NoError(t, err)
	s, err := newStorage(t.Context(), config, &QCDeserializer{verifier: &verifier}, tracker)
	require.NoError(t, err)
	return s
}

// finalizeBlock returns a finalization of [block] signed by a quorum of [configs].
func finalizeBlock(t *testing.T, configs []*Config, block metadata.StateMachineBlock) common.Finalization {
	return newTestFinalization(t, configs, common.BlockHeader{
		ProtocolMetadata: block.Metadata.SimplexProtocolMetadata,
		Digest:           block.Digest(),
	})
}

// TestStorageInitNumBlocks tests the number of blocks after a restart, depending
// on how far [Storage.Index] got with the block at sequence 1.
func TestStorageInitNumBlocks(t *testing.T) {
	tests := []struct {
		name           string
		stored         bool
		accepted       bool
		countUpdated   bool
		expectedBlocks uint64
	}{
		{
			name:           "never indexed",
			expectedBlocks: 1,
		},
		{
			name:           "crashed before accepting the inner block",
			stored:         true,
			expectedBlocks: 1,
		},
		{
			name:           "crashed after accepting the inner block",
			stored:         true,
			accepted:       true,
			expectedBlocks: 2,
		},
		{
			name:           "indexed",
			stored:         true,
			accepted:       true,
			countUpdated:   true,
			expectedBlocks: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			genesis := newStateMachineBlock(nil)
			block := newStateMachineBlock(&genesis)
			innerBlock := block.InnerBlock.(*Block).Block.(*wrappedBlock)

			configs := newNetworkConfigs(t, 1)
			config := configs[0]
			config.VM = innerBlock.vm

			if tt.stored {
				s := &Storage{db: config.DB}
				require.NoError(t, s.putIndexedBlock(block, finalizeBlock(t, configs, block)))
			}
			if tt.accepted {
				require.NoError(t, innerBlock.Accept(t.Context()))
			}
			if tt.countUpdated {
				require.NoError(t, database.PutUInt64(config.DB, numBlocksKey, 2))
			}

			s := newTestStorage(t, config, newBlockTracker(config.VM))
			require.Equal(t, tt.expectedBlocks, s.NumBlocks())

			// A corrected count must also be persisted.
			persisted, err := database.WithDefault(database.GetUInt64, config.DB, numBlocksKey, 1)
			require.NoError(t, err)
			require.Equal(t, tt.expectedBlocks, persisted)
		})
	}
}

func TestStorageGetBlock(t *testing.T) {
	genesis := newStateMachineBlock(nil)
	child := newStateMachineBlock(&genesis)
	genesisBlock := genesis.InnerBlock.(*Block)

	configs := newNetworkConfigs(t, 1)
	config := configs[0]
	config.VM = genesisBlock.Block.(*wrappedBlock).vm
	s := newTestStorage(t, config, genesisBlock.blockTracker)

	// Genesis is always indexed.
	block, finalization, err := s.GetBlock(0)
	require.NoError(t, err)
	require.Equal(t, genesis.Digest(), block.Digest())
	require.Equal(t, &common.Finalization{}, finalization)

	_, _, err = s.GetBlock(1)
	require.ErrorIs(t, err, common.ErrBlockNotFound)

	// Once [child] is indexed, it can be retrieved.
	require.NoError(t, child.InnerBlock.Verify(t.Context(), pChainHeight))
	childFinalization := finalizeBlock(t, configs, child)
	require.NoError(t, s.Index(t.Context(), child, childFinalization))

	block, finalization, err = s.GetBlock(1)
	require.NoError(t, err)
	require.Equal(t, child.Digest(), block.Digest())
	require.Equal(t, childFinalization.QC.Bytes(), finalization.QC.Bytes())
}

func TestStorageIndexFails(t *testing.T) {
	genesis := newStateMachineBlock(nil)
	child1 := newStateMachineBlock(&genesis)
	child2 := newStateMachineBlock(&child1)
	genesisBlock := genesis.InnerBlock.(*Block)

	configs := newNetworkConfigs(t, 1)
	config := configs[0]
	config.VM = genesisBlock.Block.(*wrappedBlock).vm

	noQC := finalizeBlock(t, configs, child1)
	noQC.QC = nil

	tests := []struct {
		name         string
		block        metadata.StateMachineBlock
		finalization common.Finalization
		expectedErr  error
	}{
		{
			name:         "already indexed",
			block:        genesis,
			finalization: finalizeBlock(t, configs, genesis),
			expectedErr:  errUnexpectedSeq,
		},
		{
			name:         "too high seq",
			block:        child2,
			finalization: finalizeBlock(t, configs, child2),
			expectedErr:  errUnexpectedSeq,
		},
		{
			name:         "finalization of another block",
			block:        child1,
			finalization: finalizeBlock(t, configs, child2),
			expectedErr:  errMismatchedDigest,
		},
		{
			name:         "no quorum certificate",
			block:        child1,
			finalization: noQC,
			expectedErr:  errInvalidQC,
		},
		{
			name:         "not verified",
			block:        child1,
			finalization: finalizeBlock(t, configs, child1),
			expectedErr:  errDigestNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStorage(t, config, genesisBlock.blockTracker)
			require.ErrorIs(t, s.Index(t.Context(), tt.block, tt.finalization), tt.expectedErr)
			require.Equal(t, uint64(1), s.NumBlocks())
		})
	}
}

// TestStorageIndex indexes blocks with and without inner blocks, and verifies
// that they can be retrieved, including after a restart.
func TestStorageIndex(t *testing.T) {
	ctx := t.Context()
	prev := newStateMachineBlock(nil)
	lastInnerBlock := prev.InnerBlock.(*Block)
	vm := lastInnerBlock.Block.(*wrappedBlock).vm

	configs := newNetworkConfigs(t, 4)
	config := configs[0]
	config.VM = vm
	s := newTestStorage(t, config, lastInnerBlock.blockTracker)

	var (
		blocks        []metadata.StateMachineBlock
		finalizations []common.Finalization
	)

	// The first block is the zero block, which never has an inner block.
	for _, hasInnerBlock := range []bool{false, false, true, false, true, true, false} {
		var innerBlock common.VMBlock
		if hasInnerBlock {
			lastInnerBlock = newTestBlock(newBlockConfig{prev: lastInnerBlock})
			require.NoError(t, lastInnerBlock.Verify(ctx, pChainHeight))
			innerBlock = lastInnerBlock
		}
		block := newChildBlock(&prev, innerBlock)

		finalization := finalizeBlock(t, configs, block)
		require.NoError(t, s.Index(ctx, block, finalization))

		lastAccepted, err := vm.LastAccepted(ctx)
		require.NoError(t, err)
		require.Equal(t, ids.ID(lastInnerBlock.Digest()), lastAccepted)

		blocks = append(blocks, block)
		finalizations = append(finalizations, finalization)
		prev = block
	}

	require.Equal(t, uint64(len(blocks)+1), s.NumBlocks()) // includes genesis

	// Simulate a restart by opening a new storage on the same database and VM.
	// The number of blocks must be restored, even though the VM's height is lower.
	restarted := newTestStorage(t, config, newBlockTracker(vm))
	require.Equal(t, s.NumBlocks(), restarted.NumBlocks())

	for _, s := range []*Storage{s, restarted} {
		for i, expected := range blocks {
			block, finalization, err := s.GetBlock(uint64(i + 1))
			require.NoError(t, err)
			require.Equal(t, expected.InnerBlock == nil, block.InnerBlock == nil)
			require.Equal(t, expected.Digest(), block.Digest())

			// Compare encodings, since BlockHeader caches its canoto size in an unexported field.
			require.Equal(t, finalizations[i].Finalization.Bytes(), finalization.Finalization.Bytes())
			require.Equal(t, finalizations[i].QC.Bytes(), finalization.QC.Bytes())
		}
	}
}
