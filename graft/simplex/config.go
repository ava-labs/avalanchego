// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/graft/simplex/simplex"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

const (
	// DefaultWALGCInterval is the WALGCInterval used when none is configured.
	DefaultWALGCInterval uint64 = 10_000
	// DefaultMaxNetworkDelay is the MaxNetworkDelay used when none is configured.
	DefaultMaxNetworkDelay = 5 * time.Second
)

var ErrInvalidParameters = errors.New("simplex parameters must be valid")

type ParameterConfig struct {
	// WALMaxSizeBytes is the maximum size, in bytes, that a write-ahead log may reach
	// before it is closed and a new one is started. Zero selects the default.
	WALMaxSizeBytes uint64 `json:"walMaxSizeBytes" yaml:"walMaxSizeBytes"`
	// MaxNetworkDelay is the assumed upper bound on the network delay for messages to be delivered.
	// Must not be negative. Zero selects DefaultMaxNetworkDelay.
	MaxNetworkDelay time.Duration `json:"maxNetworkDelay" yaml:"maxNetworkDelay"`
	// MaxRoundWindow is the maximum number of rounds that can be stored in memory.
	// Defaults to simplex.DefaultMaxRoundWindow.
	MaxRoundWindow uint64 `json:"maxRoundWindow" yaml:"maxRoundWindow"`
	// WALGCInterval is the number of indexed blocks between WAL garbage collections.
	// Defaults to DefaultWALGCInterval.
	WALGCInterval uint64 `json:"walGCInterval" yaml:"walGCInterval"`
	// MaxBlacklistedRounds is the maximum number of rounds a node may remain blacklisted for.
	// Changing it takes effect gradually, as each block may only move the value recorded in the chain by a single orbit.
	// Defaults to DefaultMaxBlacklistedRounds
	MaxBlacklistedRounds uint16 `json:"maxBlacklistedRounds" yaml:"maxBlacklistedRounds"`
	// LastNonSimplexBlock is the height of the last non simplex block. If the network started with simplex consensus this should be 0, or empty.
	LastNonSimplexBlock uint64 `json:"lastNonSimplexBlock" yaml:"lastNonSimplexBlock"`
}

func (p ParameterConfig) Verify() error {
	if p.MaxNetworkDelay < 0 {
		return fmt.Errorf("%w: maxNetworkDelay must not be negative", ErrInvalidParameters)
	}
	return nil
}

// setDefaults sets every unset (zero) parameter to its default.
func (p *ParameterConfig) setDefaults() {
	if p.MaxNetworkDelay == 0 {
		p.MaxNetworkDelay = DefaultMaxNetworkDelay
	}
	if p.MaxRoundWindow == 0 {
		p.MaxRoundWindow = simplex.DefaultMaxRoundWindow
	}
	if p.MaxBlacklistedRounds == 0 {
		p.MaxBlacklistedRounds = simplex.DefaultMaxBlacklistedRounds
	}
	if p.WALGCInterval == 0 {
		p.WALGCInterval = DefaultWALGCInterval
	}
}

// PlatformChain is an interface that abstracts the interaction with the P-chain.
type PlatformChain interface {
	GetValidatorSet(pChainHeight uint64) (metadata.NodePKMappings, error)
	// GenesisValidatorSet returns the first ever validator set for this network.
	GenesisValidatorSet() metadata.NodePKMappings
	// GetMinimumHeight returns the minimum height of the block still in the proposal window.
	GetMinimumHeight() (uint64, error)
	// GetCurrentHeight returns the current height of the P-chain.
	GetCurrentHeight() (uint64, error)
	// WaitForProgress should block until either the context is cancelled, or the P-chain height has increased from the provided pChainHeight.
	WaitForProgress(ctx context.Context, pChainHeight uint64) error
	// LastNonSimplexBlockPChainHeight returns the P-chain height of the last non-simplex block in the chain.
	LastNonSimplexBlockPChainHeight() uint64
}

type Broadcaster interface {
	Broadcast(msg *common.Message)
}

// Sender is an interface that defines the ability to send messages to other nodes in the network.
type Sender interface {
	// Send sends a message to the given destination node
	Send(msg *common.Message, destination common.NodeID)
}

type VM interface {
	// BuildBlock builds a block given the current context and the P-chain height.
	BuildBlock(ctx context.Context, pChainHeight uint64) (common.VMBlock, error)

	// WaitForPendingBlock returns when either the given context is cancelled,
	// or when the VM signals that a block should be built.
	WaitForPendingBlock(ctx context.Context)

	// ParseBlock parses the given block bytes into a VMBlock.
	ParseBlock(context.Context, []byte) (common.VMBlock, error)
}

type Storage interface {
	// GetBlock retrieves the block and finalization at [seq] with the given digest.
	// If the digest is nil, the block with the given sequence number is returned.
	// If [seq] the block cannot be found, returns ErrBlockNotFound.
	GetBlock(seq uint64) (metadata.StateMachineBlock, *common.Finalization, error)

	// NumBlocks returns the number of blocks stored in the storage.
	NumBlocks() uint64

	// Index indexes the given block and finalization in the storage.
	Index(ctx context.Context, block common.VerifiedBlock, certificate common.Finalization) error
}

type CryptoOps interface {
	// Sign signs the given message.
	Sign(message []byte) (common.SignatureBytes, error)
	// AggregateKeys combines the given public keys into a single aggregated public key.
	AggregateKeys(keys ...common.PublicKeyBytes) (common.PublicKeyBytes, error)
	// VerifySignature verifies that signature is a valid signature over message by the holder of publicKey.
	VerifySignature(message []byte, signature common.SignatureBytes, publicKey common.PublicKeyBytes) error
	// CreateSignatureAggregator creates a new signature aggregator for the given nodes.
	CreateSignatureAggregator([]common.Node) common.SignatureAggregator
	// DeserializeQuorumCertificate deserializes the given bytes into a QuorumCertificate.
	DeserializeQuorumCertificate(bytes []byte) (common.QuorumCertificate, error)
}
