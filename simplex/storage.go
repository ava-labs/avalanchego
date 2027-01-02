// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

//go:generate go tool canoto $GOFILE

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync/atomic"

	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/logging"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

var (
	_ simplex.Storage = (*Storage)(nil)

	errUnexpectedSeq       = errors.New("unexpected sequence number")
	errInvalidQC           = errors.New("invalid quorum certificate")
	errMismatchedDigest    = errors.New("mismatched digest in finalization")
	errUnexpectedBlockType = errors.New("unexpected inner block type")

	numBlocksKey = []byte("n")
)

// indexedBlockPrefix maps a sequence to its [canotoIndexedBlock].
const indexedBlockPrefix = "b"

type Storage struct {
	// numBlocks represents the number of blocks indexed in storage, also known as the height of the chain.
	// It is persisted under [numBlocksKey].
	numBlocks atomic.Uint64

	// db is the underlying database used to store everything but the inner blocks, which are stored by the VM.
	db database.KeyValueReaderWriter

	lastNonSimplexBlockHeight uint64

	// deserializer is used to deserialize quorum certificates from bytes.
	deserializer common.QCDeserializer

	// blockTracker is used to manage blocks that have been indexed.
	blockTracker *blockTracker

	vm block.ChainVM

	log logging.Logger
}

// newStorage restores the storage from [config.DB] and the VM's last accepted block.
// The VM is assumed to be initialized before calling this function.
func newStorage(ctx context.Context, config *Config, qcDeserializer common.QCDeserializer, blockTracker *blockTracker) (*Storage, error) {
	s := &Storage{
		db:                        config.DB,
		vm:                        config.VM,
		deserializer:              qcDeserializer,
		blockTracker:              blockTracker,
		log:                       config.Log,
		lastNonSimplexBlockHeight: 0,
	}

	lastAcceptedID, err := config.VM.LastAccepted(ctx)
	if err != nil {
		return nil, err
	}

	if err := s.initNumBlocks(lastAcceptedID); err != nil {
		return nil, fmt.Errorf("failed to initialize number of blocks: %w", err)
	}

	return s, nil
}

// initNumBlocks sets the number of indexed blocks. If we crashed in [Storage.Index]
// after the VM accepted the inner block but before the count was updated, the block is
// already fully stored, so only the count is corrected.
func (s *Storage) initNumBlocks(lastAcceptedID ids.ID) error {
	numBlocks, err := database.WithDefault(database.GetUInt64, s.db, numBlocksKey, s.lastNonSimplexBlockHeight+1)
	if err != nil {
		return err
	}

	next, err := s.getIndexedBlock(numBlocks)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		return err
	}

	// [Storage.Index] stores the inner block ID before the VM accepts the block, and updates
	// the count after. If the VM already accepted the next block this means we crashed before saving numBlocks.
	if err == nil && next.InnerBlockID == lastAcceptedID {
		numBlocks++
		if err := database.PutUInt64(s.db, numBlocksKey, numBlocks); err != nil {
			return err
		}
	}

	s.numBlocks.Store(numBlocks)
	return nil
}

func (s *Storage) NumBlocks() uint64 {
	return s.numBlocks.Load()
}

// GetBlock returns the block and finalization at [seq].
// If [seq] has not been indexed, returns [common.ErrBlockNotFound].
func (s *Storage) GetBlock(seq uint64) (metadata.StateMachineBlock, *common.Finalization, error) {
	if seq >= s.numBlocks.Load() {
		return metadata.StateMachineBlock{}, nil, common.ErrBlockNotFound
	}

	// Blocks accepted before Simplex, including genesis, have no metadata or finalization.
	// Simplex expects a non-nil finalization for every stored block, so return an empty one.
	if seq <= s.lastNonSimplexBlockHeight {
		block, err := s.getNonSimplexBlock(context.TODO(), seq)
		if err != nil {
			s.log.Error("Error retrieving non-Simplex block", zap.Uint64("seq", seq), zap.Error(err))
			return metadata.StateMachineBlock{}, nil, fmt.Errorf("failed to retrieve non-Simplex block: %w", err)
		}
		return metadata.StateMachineBlock{InnerBlock: block}, &common.Finalization{}, nil
	}

	// [seq] has been indexed, so failing to retrieve any part of it is an error.
	b, finalization, err := s.retrieveIndexedBlock(context.TODO(), seq)
	if err != nil {
		s.log.Error("Error retrieving block from storage", zap.Uint64("seq", seq), zap.Error(err))
		return metadata.StateMachineBlock{}, nil, err
	}
	return b, &finalization, nil
}

func (s *Storage) retrieveIndexedBlock(ctx context.Context, seq uint64) (metadata.StateMachineBlock, common.Finalization, error) {
	indexed, err := s.getIndexedBlock(seq)
	if err != nil {
		return metadata.StateMachineBlock{}, common.Finalization{}, err
	}

	finalization, err := indexed.toFinalization(s.deserializer)
	if err != nil {
		return metadata.StateMachineBlock{}, common.Finalization{}, fmt.Errorf("failed to parse finalization: %w", err)
	}

	var b metadata.StateMachineBlock
	if err := b.Metadata.UnmarshalCanoto(indexed.Metadata); err != nil {
		return metadata.StateMachineBlock{}, common.Finalization{}, fmt.Errorf("failed to parse metadata: %w", err)
	}

	if indexed.InnerBlockID == ids.Empty {
		return b, finalization, nil
	}

	innerBlock, err := s.vm.GetBlock(ctx, indexed.InnerBlockID)
	if err != nil {
		return metadata.StateMachineBlock{}, common.Finalization{}, fmt.Errorf("failed to retrieve inner block %s: %w", indexed.InnerBlockID, err)
	}
	b.InnerBlock = newBlock(innerBlock, s.blockTracker)
	return b, finalization, nil
}

// Index stores the block and its finalization, and accepts its inner block, if it has one.
func (s *Storage) Index(ctx context.Context, block metadata.StateMachineBlock, finalization common.Finalization) error {
	seq := block.Metadata.SimplexProtocolMetadata.Seq
	if numBlocks := s.numBlocks.Load(); seq != numBlocks {
		return fmt.Errorf("%w: expected %d, got %d", errUnexpectedSeq, numBlocks, seq)
	}
	if digest := block.Digest(); digest != finalization.Finalization.Digest {
		return fmt.Errorf("%w: expected %s, got %s", errMismatchedDigest, digest, finalization.Finalization.Digest)
	}
	if finalization.QC == nil {
		return errInvalidQC
	}

	if err := s.putIndexedBlock(block, finalization); err != nil {
		return fmt.Errorf("failed to store block: %w", err)
	}

	// Without an inner block there is nothing to accept. Tracked inner blocks stay
	// undecided, since a later block may still include one of them.
	if block.InnerBlock != nil {
		innerBlock, ok := block.InnerBlock.(*Block)
		if !ok {
			return fmt.Errorf("%w: %T", errUnexpectedBlockType, block.InnerBlock)
		}
		if err := s.blockTracker.indexBlock(ctx, innerBlock.Block); err != nil {
			return fmt.Errorf("failed to index block: %w", err)
		}
	}

	// Only increment numBlocks after successful indexing
	if err := database.PutUInt64(s.db, numBlocksKey, seq+1); err != nil {
		return fmt.Errorf("failed to store number of blocks: %w", err)
	}
	s.numBlocks.Store(seq + 1)
	return nil
}

// getNonSimplexBlock returns the block accepted at [height] before Simplex was enabled.
func (s *Storage) getNonSimplexBlock(ctx context.Context, height uint64) (*Block, error) {
	blockID, err := s.vm.GetBlockIDAtHeight(ctx, height)
	if err != nil {
		return nil, err
	}
	b, err := s.vm.GetBlock(ctx, blockID)
	if err != nil {
		return nil, err
	}
	return newBlock(b, s.blockTracker), nil
}

// putIndexedBlock stores everything but the inner block, which is stored by the VM.
func (s *Storage) putIndexedBlock(block metadata.StateMachineBlock, finalization common.Finalization) error {
	seq := block.Metadata.SimplexProtocolMetadata.Seq
	indexed := canotoIndexedBlock{
		Finalization: finalization.Finalization.Bytes(),
		QC:           finalization.QC.Bytes(),
		Metadata:     block.Metadata.MarshalCanoto(),
	}
	if block.InnerBlock != nil {
		indexed.InnerBlockID = block.InnerBlock.Digest()
	}
	return s.db.Put(indexedBlockKey(seq), indexed.MarshalCanoto())
}

func (s *Storage) getIndexedBlock(seq uint64) (*canotoIndexedBlock, error) {
	bytes, err := s.db.Get(indexedBlockKey(seq))
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve indexed block: %w", err)
	}

	indexed := &canotoIndexedBlock{}
	if err := indexed.UnmarshalCanoto(bytes); err != nil {
		return nil, fmt.Errorf("failed to parse indexed block: %w", err)
	}
	return indexed, nil
}

func indexedBlockKey(seq uint64) []byte {
	return binary.BigEndian.AppendUint64([]byte(indexedBlockPrefix), seq)
}

type canotoIndexedBlock struct {
	Finalization []byte `canoto:"bytes,1"`
	QC           []byte `canoto:"bytes,2"`
	Metadata     []byte `canoto:"bytes,3"`
	// InnerBlockID is [ids.Empty] if there is no inner block.
	InnerBlockID ids.ID `canoto:"fixed bytes,4"`

	canotoData canotoData_canotoIndexedBlock
}

// toFinalization parses the stored finalization and its quorum certificate.
func (c *canotoIndexedBlock) toFinalization(d common.QCDeserializer) (common.Finalization, error) {
	var finalization common.Finalization
	if err := finalization.Finalization.FromBytes(c.Finalization); err != nil {
		return common.Finalization{}, err
	}

	qc, err := d.DeserializeQuorumCertificate(c.QC)
	if err != nil {
		return common.Finalization{}, err
	}

	finalization.QC = qc
	return finalization, nil
}
