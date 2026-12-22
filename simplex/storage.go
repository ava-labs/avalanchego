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
	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/logging"
)

var (
	_               simplex.Storage = (*Storage)(nil)
	genesisMetadata                 = common.ProtocolMetadata{
		Version: 0,
		Epoch:   0,
		Round:   0,
		Seq:     0,
	}

	errUnexpectedSeq        = errors.New("unexpected sequence number")
	errInvalidQC            = errors.New("invalid quorum certificate")
	errMismatchedDigest     = errors.New("mismatched digest in finalization")
	errMismatchedPrevDigest = errors.New("prev digest does not match block parent")
	errUnexpectedBlockType  = errors.New("unexpected inner block type")

	finalizationPrefix  = []byte("f")
	blockMetadataPrefix = []byte("b")
)

type Storage struct {
	// numBlocks represents the number of blocks indexed in storage, also known as the height of the chain
	numBlocks atomic.Uint64

	// db is the underlying database used to store finalizations.
	db database.KeyValueReaderWriter

	lastNonSimplexBlockHeight uint64

	// genesisBlock is the genesis block data. It is stored as the first block in the storage.
	genesisBlock *Block

	// lastIndexed is the last indexed block digest.
	lastIndexedDigest common.Digest

	// deserializer is used to deserialize quorum certificates from bytes.
	deserializer common.QCDeserializer

	// blockTracker is used to manage blocks that have been indexed.
	blockTracker *blockTracker

	vm block.ChainVM

	log logging.Logger
}

// newStorage creates a new prefixed database to store
// finalizations according to their sequence numbers.
// The VM is assumed to be initialized before calling this function.
func newStorage(ctx context.Context, config *Config, qcDeserializer common.QCDeserializer, blockTracker *blockTracker) (*Storage, error) {
	genesisBlock, err := getGenesisBlock(ctx, config, blockTracker)
	if err != nil {
		return nil, err
	}

	s := &Storage{
		db:                        config.DB,
		genesisBlock:              genesisBlock,
		vm:                        config.VM,
		deserializer:              qcDeserializer,
		blockTracker:              blockTracker,
		log:                       config.Log,
		lastNonSimplexBlockHeight: 0,
	}

	lastAccepted, err := config.VM.LastAccepted(ctx)
	if err != nil {
		return nil, err
	}
	lastAcceptedBlock, err := config.VM.GetBlock(ctx, lastAccepted)
	if err != nil {
		return nil, err
	}
	s.numBlocks.Store(lastAcceptedBlock.Height() + 1)

	// set the last accepted digest by retrieving the last accepted simplex block
	lastAcceptedSimplexBlock, _, err := s.GetBlock(lastAcceptedBlock.Height())
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve last accepted simplex block: %w", err)
	}
	s.lastIndexedDigest = lastAcceptedSimplexBlock.Digest()

	return s, nil
}

func (s *Storage) NumBlocks() uint64 {
	return s.numBlocks.Load()
}

// Retrieve returns the block and finalization at [seq].
// If [seq] is not found, returns common.ErrBlockNotFound.
func (s *Storage) GetBlock(seq uint64) (metadata.StateMachineBlock, *common.Finalization, error) {
	// The genesis block doesn't have a finalization, so we need to handle it specifically.
	// Simplex expects a non-nil finalization for every stored block, and treats one
	// without a QC as the genesis finalization.
	if seq == 0 {
		return metadata.StateMachineBlock{
			InnerBlock: s.genesisBlock,
			Metadata:   metadata.StateMachineMetadata{},
		}, &common.Finalization{}, nil
	}

	block, err := getBlock(context.TODO(), s.vm, seq)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return metadata.StateMachineBlock{}, nil, common.ErrBlockNotFound
		}
		s.log.Error("Error retrieving block from storage", zap.Uint64("seq", seq), zap.Error(err))
		return metadata.StateMachineBlock{}, nil, err
	}

	if seq <= s.lastNonSimplexBlockHeight {
		return metadata.StateMachineBlock{}, nil, errors.New("TODO")
	}

	finalization, err := s.retrieveFinalization(seq)
	if err != nil {
		return metadata.StateMachineBlock{}, nil, err
	}

	md, err := s.retrieveMetadata(seq)
	if err != nil {
		return metadata.StateMachineBlock{}, nil, err
	}

	b := metadata.StateMachineBlock{
		InnerBlock: newBlock(block, s.blockTracker),
		Metadata:   md,
	}

	return b, &finalization, nil
}

// Index indexes the finalization in the storage.
// It stores the finalization bytes and increments numBlocks.
func (s *Storage) Index(ctx context.Context, block metadata.StateMachineBlock, finalization common.Finalization) error {
	bh := block.Metadata.SimplexProtocolMetadata
	digest := block.Digest()
	numBlocks := s.numBlocks.Load()
	if numBlocks != bh.Seq {
		s.log.Error("Attempted to index block with mismatched sequence number",
			zap.Uint64("expected", numBlocks),
			zap.Uint64("got", bh.Seq))
		return fmt.Errorf("%w: expected %d, got %d", errUnexpectedSeq, numBlocks, bh.Seq)
	}

	if s.lastIndexedDigest != bh.Prev {
		s.log.Error("Attempted to index block with mismatched previous digest",
			zap.Stringer("expected", s.lastIndexedDigest),
			zap.Stringer("got", bh.Prev))

		return fmt.Errorf("%w: expected %s, got %s", errMismatchedPrevDigest, s.lastIndexedDigest, bh.Prev)
	}

	if digest != finalization.Finalization.Digest {
		s.log.Error("Attempted to index block with mismatched digest",
			zap.Stringer("expected", digest),
			zap.Stringer("got", finalization.Finalization.Digest))
		return fmt.Errorf("%w: expected %d, got %d", errMismatchedDigest, digest, finalization.Finalization.Digest)
	}

	if finalization.QC == nil {
		s.log.Error("Attempted to index block with no quorum certificate", zap.Stringer("blockID", digest))
		return errInvalidQC
	}

	innerBlock, ok := block.InnerBlock.(*Block)
	if !ok {
		return fmt.Errorf("%w: %T", errUnexpectedBlockType, block.InnerBlock)
	}

	finalizationBytes := finalizationToBytes(finalization)
	if err := s.db.Put(finalizationKey(bh.Seq), finalizationBytes); err != nil {
		return fmt.Errorf("failed to store finalization: %w", err)
	}

	metadataBytes := block.Metadata.MarshalCanoto()
	if err := s.db.Put(blockMetadataKey(bh.Seq), metadataBytes); err != nil {
		return fmt.Errorf("failed to store metadata: %w", err)
	}

	if err := s.blockTracker.indexBlock(ctx, innerBlock.Block); err != nil {
		return fmt.Errorf("failed to index block: %w", err)
	}

	s.numBlocks.Add(1) // only increment numBlocks after successful indexing
	s.lastIndexedDigest = digest
	return nil
}

func finalizationKey(seq uint64) []byte {
	seqBuff := make([]byte, len(finalizationPrefix)+8)
	copy(seqBuff, finalizationPrefix)
	binary.BigEndian.PutUint64(seqBuff[len(finalizationPrefix):], seq)
	return seqBuff
}

func blockMetadataKey(seq uint64) []byte {
	seqBuff := make([]byte, len(blockMetadataPrefix)+8)
	copy(seqBuff, blockMetadataPrefix)
	binary.BigEndian.PutUint64(seqBuff[len(blockMetadataPrefix):], seq)
	return seqBuff
}

// getGenesisBlock returns the genesis block wrapped as a Block instance.
func getGenesisBlock(ctx context.Context, config *Config, blockTracker *blockTracker) (*Block, error) {
	snowmanGenesis, err := getBlock(ctx, config.VM, 0)
	if err != nil {
		return nil, err
	}

	genesis := &Block{
		Block:        snowmanGenesis,
		blockTracker: blockTracker,
	}

	return genesis, nil
}

// retrieveFinalization retrieves the finalization at [seq].
// If the finalization is not found, it returns false.
func (s *Storage) retrieveFinalization(seq uint64) (common.Finalization, error) {
	finalizationBytes, err := s.db.Get(finalizationKey(seq))
	if err != nil {
		if err == database.ErrNotFound {
			return common.Finalization{}, common.ErrBlockNotFound
		}
		s.log.Debug("Failed to retrieve finalization", zap.Uint64("seq", seq), zap.Error(err))
		return common.Finalization{}, err
	}

	var canotoFinalization canotoFinalization
	if err := canotoFinalization.UnmarshalCanoto(finalizationBytes); err != nil {
		return common.Finalization{}, err
	}

	return canotoFinalization.toFinalization(s.deserializer)
}

func (s *Storage) retrieveMetadata(seq uint64) (metadata.StateMachineMetadata, error) {
	metadataBytes, err := s.db.Get(blockMetadataKey(seq))
	if err != nil {
		if err == database.ErrNotFound {
			return metadata.StateMachineMetadata{}, nil
		}
		s.log.Debug("Failed to retrieve block metadata", zap.Uint64("seq", seq), zap.Error(err))
		return metadata.StateMachineMetadata{}, err
	}

	var md metadata.StateMachineMetadata
	if err := md.UnmarshalCanoto(metadataBytes); err != nil {
		return metadata.StateMachineMetadata{}, fmt.Errorf("failed to parse block metadata: %w", err)
	}

	return md, nil
}

func getBlock(ctx context.Context, vm block.ChainVM, height uint64) (snowman.Block, error) {
	id, err := vm.GetBlockIDAtHeight(ctx, height)
	if err != nil {
		return nil, err
	}

	return vm.GetBlock(ctx, id)
}

// finalizationToBytes serializes the common.Finalization into bytes.
func finalizationToBytes(finalization common.Finalization) []byte {
	cFinalization := canotoFinalization{
		Finalization: finalization.Finalization.Bytes(),
		QC:           finalization.QC.Bytes(),
	}
	return cFinalization.MarshalCanoto()
}

type canotoFinalization struct {
	Finalization []byte `canoto:"bytes,1"`
	QC           []byte `canoto:"bytes,2"`

	canotoData canotoData_canotoFinalization
}

// finalizationFromBytes deserialized the bytes into a common.Finalization.
func (c *canotoFinalization) toFinalization(d common.QCDeserializer) (common.Finalization, error) {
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
