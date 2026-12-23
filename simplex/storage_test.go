// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman/snowmantest"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/snow/snowtest"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

func TestStorageNew(t *testing.T) {
	ctx := t.Context()
	child := snowmantest.BuildChild(snowmantest.Genesis)
	tests := []struct {
		name           string
		vm             block.ChainVM
		expectedBlocks uint64
		db             database.KeyValueReaderWriter
	}{
		{
			name:           "last accepted is genesis",
			vm:             newTestVM(),
			expectedBlocks: 1,
			db:             memdb.New(),
		},
		{
			name: "last accepted is not genesis",
			vm: func() block.ChainVM {
				vm := newTestVM()
				vm.blocks[child.ID()] = child
				return vm
			}(),
			db: func() database.KeyValueReaderWriter {
				db := memdb.New()
				finalization := newTestFinalization(t, newNetworkConfigs(t, 1), common.BlockHeader{
					ProtocolMetadata: common.ProtocolMetadata{
						Round: 1,
						Seq:   1,
					},
				})
				require.NoError(t, db.Put(finalizationKey(1), finalizationToBytes(finalization)))
				return db
			}(),
			expectedBlocks: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := newEngineConfig(t, 1)
			crypto := &tmpCryptoOps{}
			config.VM = tt.vm
			config.DB = tt.db
			s, err := newStorage(ctx, config, crypto, nil)
			require.NoError(t, err)
			require.Equal(t, tt.expectedBlocks, s.NumBlocks())
		})
	}
}

func TestStorageGetBlock(t *testing.T) {
	numNodes := 4
	genesis := newTestBlock(newBlockConfig{})

	ctx := t.Context()
	crypto := &tmpCryptoOps{}
	config := newEngineConfig(t, uint64(numNodes))

	tests := []struct {
		name                 string
		seq                  uint64
		expectedBlock        metadata.StateMachineBlock
		expectedFinalization *common.Finalization
		expectedErr          error
	}{
		{
			name: "retrieve genesis block",
			seq:  0,
			expectedBlock: metadata.StateMachineBlock{
				InnerBlock: newBlock(snowmantest.Genesis, genesis.blockTracker),
			},
			expectedFinalization: &common.Finalization{},
			expectedErr:          nil,
		},
		{
			name:                 "seq not found",
			seq:                  1,
			expectedBlock:        metadata.StateMachineBlock{},
			expectedFinalization: nil,
			expectedErr:          common.ErrBlockNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := newStorage(ctx, config, crypto, genesis.blockTracker)
			require.NoError(t, err)

			block, finalization, err := s.GetBlock(tt.seq)
			require.Equal(t, tt.expectedBlock, block)
			require.Equal(t, tt.expectedFinalization, finalization)
			require.ErrorIs(t, err, tt.expectedErr)
		})
	}
}

func TestStorageIndexFails(t *testing.T) {
	ctx := t.Context()
	numNodes := uint64(4)
	genesis := newStateMachineBlock(nil)
	child1 := newStateMachineBlock(&genesis)
	child2 := newStateMachineBlock(&child1)

	configs := newNetworkConfigs(t, numNodes)
	crypto := &tmpCryptoOps{}
	config := configs[0]
	config.VM = genesis.InnerBlock.(*Block).Block.(*wrappedBlock).vm

	tests := []struct {
		name          string
		expectedError error
		finalization  common.Finalization
		block         metadata.StateMachineBlock
	}{
		{
			name:          "index genesis block",
			expectedError: errUnexpectedSeq,
			block:         genesis,
			finalization:  common.Finalization{},
		},
		{
			name:          "index invalid qc",
			expectedError: errInvalidQC,
			block:         child1,
			finalization: common.Finalization{
				QC: nil, // no quorum certificate
				Finalization: common.ToBeSignedFinalization{
					BlockHeader: metadataToBH(child1.Metadata, child1.Digest()),
				},
			},
		},
		{
			name:          "mismatched digest",
			expectedError: errMismatchedDigest,
			block:         child1,
			finalization: func() common.Finalization {
				f := newTestFinalization(t, configs, metadataToBH(child1.Metadata, child1.Digest()))
				f.Finalization.Digest = [32]byte{1, 2, 3} // set an invalid digest
				return f
			}(),
		},
		{
			name:          "indexing too high seq",
			expectedError: errUnexpectedSeq,
			block:         child2, // index child2 before child1
			finalization:  newTestFinalization(t, configs, metadataToBH(child2.Metadata, child1.Digest())),
		},
		{
			name:          "indexing before verifying",
			expectedError: errDigestNotFound,
			block:         child1,
			finalization:  newTestFinalization(t, configs, metadataToBH(child1.Metadata, child1.Digest())),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := newStorage(ctx, configs[0], crypto, genesis.InnerBlock.(*Block).blockTracker)
			require.NoError(t, err)

			err = s.Index(ctx, tt.block, tt.finalization)
			require.ErrorIs(t, err, tt.expectedError)

			if tt.block.Metadata.SimplexProtocolMetadata.Seq != 0 {
				// ensure that the block is not retrievable
				block, finalization, err := s.GetBlock(tt.block.Metadata.SimplexProtocolMetadata.Seq)
				require.ErrorIs(t, err, common.ErrBlockNotFound)
				require.Equal(t, metadata.StateMachineBlock{}, block)
				require.Nil(t, finalization)
			}

			// ensure that we haven't indexed any blocks
			require.Equal(t, uint64(1), s.NumBlocks())
		})
	}
}

// TestIndexMismatchedChild tests that the previously indexed digest matches the
// previous digest of the block being indexed.
func TestIndexMismatchedChild(t *testing.T) {
	ctx := t.Context()
	numNodes := uint64(4)

	genesis := newStateMachineBlock(nil)
	child1 := newStateMachineBlock(&genesis)
	child1Sibling := newStateMachineBlock(&genesis)
	child2Nephew := newStateMachineBlock(&child1Sibling)
	genesisBlock := genesis.InnerBlock.(*Block)

	configs := newNetworkConfigs(t, numNodes)
	configs[0].VM = genesisBlock.Block.(*wrappedBlock).vm

	s, err := newStorage(ctx, configs[0], &tmpCryptoOps{}, genesisBlock.blockTracker)
	require.NoError(t, err)

	require.NoError(t, child1.InnerBlock.Verify(ctx, pChainHeight))
	require.NoError(t, child1Sibling.InnerBlock.Verify(ctx, pChainHeight))

	// Index child1
	require.NoError(t, s.Index(ctx, child1, newTestFinalization(t, configs, metadataToBH(child1.Metadata, child1.Digest()))))

	require.NoError(t, child2Nephew.InnerBlock.Verify(ctx, pChainHeight))

	// Attempt to index the wrong child (child2Nephew) that has a different previous digest
	err = s.Index(ctx, child2Nephew, newTestFinalization(t, configs, metadataToBH(child2Nephew.Metadata, child2Nephew.Digest())))
	require.ErrorIs(t, err, errMismatchedPrevDigest)
}

// TestStorageIndexSuccess indexes 10 blocks and verifies that they can be retrieved.
func TestStorageIndexSuccess(t *testing.T) {
	ctx := t.Context()
	numNodes := uint64(4)
	genesis := newStateMachineBlock(nil)
	genesisBlock := genesis.InnerBlock.(*Block)

	configs := newNetworkConfigs(t, numNodes)
	configs[0].VM = genesisBlock.Block.(*wrappedBlock).vm

	s, err := newStorage(ctx, configs[0], &tmpCryptoOps{}, genesisBlock.blockTracker)
	require.NoError(t, err)

	const numBlocks = 10
	blocks := make([]metadata.StateMachineBlock, 0, numBlocks+1)
	finalizations := make([]*common.Finalization, 0, numBlocks+1)

	blocks = append(blocks, genesis)
	finalizations = append(finalizations, &common.Finalization{}) // the genesis block has an empty finalization

	prev := genesis
	for range numBlocks {
		child := newStateMachineBlock(&prev)
		require.NoError(t, child.InnerBlock.Verify(ctx, pChainHeight))

		fin := newTestFinalization(t, configs, metadataToBH(child.Metadata, child.Digest()))
		require.NoError(t, s.Index(ctx, child, fin))

		blocks = append(blocks, child)
		finalizations = append(finalizations, &fin)
		prev = child
	}

	for i := range numBlocks + 1 {
		gotBlock, gotFin, err := s.GetBlock(uint64(i))
		require.NoError(t, err)
		require.Equal(t, blocks[i].Digest(), gotBlock.Digest())

		require.NotNil(t, gotFin)
		// Compare encodings, since BlockHeader caches its canoto size in an unexported field.
		require.Equal(t, finalizations[i].Finalization.Bytes(), gotFin.Finalization.Bytes())

		// verify that the blocks were also accepted in the VM
		accepted := blocks[i].InnerBlock.(*Block).Block.(*wrappedBlock).Status
		require.Equal(t, snowtest.Accepted, accepted)
	}

	require.Equal(t, uint64(numBlocks+1), s.NumBlocks())
}
