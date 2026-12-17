// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package wire defines the Simplex messages that are sent between nodes as
// canoto structs.
//
// This package does not depend on the Simplex consensus implementation.
// Types that also exist there, such as [BlockHeader] and [AuxiliaryInfo], are
// duplicated here and translated by the integration layer.
//
// The p2p envelope in network/wire carries [Simplex] as one of its messages, so
// this package follows the rules documented there. In particular, the encoding
// must match the Simplex messages in proto/p2p/p2p.proto for as long as nodes
// still speak protobuf, so field and reserved numbers must match it.
package wire

import (
	"encoding/json"
	"fmt"
)

//go:generate go run github.com/StephenButtolph/canoto/canoto $GOFILE

// Simplex carries a Simplex consensus message for a chain, and at most one of
// its message fields is set.
type Simplex struct {
	ChainID []byte `canoto:"bytes,1" json:",omitempty"`

	BlockProposal           *BlockProposal        `canoto:"pointer,2,Message"  json:",omitempty"`
	Vote                    *Vote                 `canoto:"pointer,3,Message"  json:",omitempty"`
	EmptyVote               *EmptyVote            `canoto:"pointer,4,Message"  json:",omitempty"`
	FinalizeVote            *Vote                 `canoto:"pointer,5,Message"  json:",omitempty"`
	Notarization            *QuorumCertificate    `canoto:"pointer,6,Message"  json:",omitempty"`
	EmptyNotarization       *EmptyNotarization    `canoto:"pointer,7,Message"  json:",omitempty"`
	Finalization            *QuorumCertificate    `canoto:"pointer,8,Message"  json:",omitempty"`
	ReplicationRequest      *ReplicationRequest   `canoto:"pointer,9,Message"  json:",omitempty"`
	ReplicationResponse     *ReplicationResponse  `canoto:"pointer,10,Message" json:",omitempty"`
	BlockDigestRequest      *BlockDigestRequest   `canoto:"pointer,11,Message" json:",omitempty"`
	AuxiliaryInfo           *AuxiliaryInfo        `canoto:"pointer,12,Message" json:",omitempty"`
	EpochTransitionApproval *ValidatorSetApproval `canoto:"pointer,13,Message" json:",omitempty"`

	canotoData canotoData_Simplex
}

var _ fmt.Stringer = (*Simplex)(nil)

// String returns s as JSON.
func (s *Simplex) String() string {
	return jsonString(s)
}

// GetChainID returns ChainID.
func (s *Simplex) GetChainID() []byte {
	return s.ChainID
}

// BlockProposal proposes a block.
type BlockProposal struct {
	Block []byte `canoto:"bytes,1" json:",omitempty"`
	Vote  Vote   `canoto:"value,2" json:",omitzero"`

	canotoData canotoData_BlockProposal
}

// Digest is a collision resistant short representation of a block.
type Digest [32]byte

// ProtocolMetadata is the protocol state at the time a block was proposed.
type ProtocolMetadata struct {
	Version uint8  `canoto:"uint,1"        json:",omitempty"`
	Epoch   uint64 `canoto:"uint,2"        json:",omitempty"`
	Round   uint64 `canoto:"uint,3"        json:",omitempty"`
	Seq     uint64 `canoto:"uint,4"        json:",omitempty"`
	Prev    Digest `canoto:"fixed bytes,5" json:",omitzero"`

	canotoData canotoData_ProtocolMetadata
}

// BlockHeader identifies a block.
type BlockHeader struct {
	ProtocolMetadata ProtocolMetadata `canoto:"value,1"       json:",omitzero"`
	Digest           Digest           `canoto:"fixed bytes,2" json:",omitzero"`

	canotoData canotoData_BlockHeader
}

// EmptyVoteMetadata identifies the round an [EmptyVote] is for.
type EmptyVoteMetadata struct {
	Epoch uint64 `canoto:"uint,1" json:",omitempty"`
	Round uint64 `canoto:"uint,2" json:",omitempty"`

	canotoData canotoData_EmptyVoteMetadata
}

// Signature is a signer's signature.
type Signature struct {
	Signer []byte `canoto:"bytes,1" json:",omitempty"`
	Value  []byte `canoto:"bytes,2" json:",omitempty"`

	canotoData canotoData_Signature
}

// Vote is a signed vote for a block.
type Vote struct {
	BlockHeader BlockHeader `canoto:"value,1" json:",omitzero"`
	Signature   Signature   `canoto:"value,2" json:",omitzero"`

	canotoData canotoData_Vote
}

// EmptyVote is a signed vote to skip a round.
type EmptyVote struct {
	Metadata  EmptyVoteMetadata `canoto:"value,1" json:",omitzero"`
	Signature Signature         `canoto:"value,2" json:",omitzero"`

	canotoData canotoData_EmptyVote
}

// QuorumCertificate is a quorum's signature on a block.
type QuorumCertificate struct {
	BlockHeader       BlockHeader `canoto:"value,1" json:",omitzero"`
	QuorumCertificate []byte      `canoto:"bytes,2" json:",omitempty"`

	canotoData canotoData_QuorumCertificate
}

// EmptyNotarization is a quorum's signature to skip a round.
type EmptyNotarization struct {
	Metadata          EmptyVoteMetadata `canoto:"value,1" json:",omitzero"`
	QuorumCertificate []byte            `canoto:"bytes,2" json:",omitempty"`

	canotoData canotoData_EmptyNotarization
}

// ReplicationRequest asks for the given sequences and rounds.
type ReplicationRequest struct {
	// Seqs are the requested sequences.
	Seqs []uint64 `canoto:"repeated uint,1" json:",omitempty"`
	// LatestRound is the latest round the sender knows of.
	LatestRound uint64 `canoto:"uint,2" json:",omitempty"`
	// Rounds are the requested rounds.
	Rounds []uint64 `canoto:"repeated uint,3" json:",omitempty"`
	// LatestFinalizedSeq is the latest finalized sequence the sender knows of.
	LatestFinalizedSeq uint64 `canoto:"uint,4" json:",omitempty"`

	canotoData canotoData_ReplicationRequest
}

// ReplicationResponse responds to a [ReplicationRequest].
type ReplicationResponse struct {
	// Data holds the requested sequences, in any order.
	Data []QuorumRound `canoto:"repeated value,1" json:",omitempty"`
	// LatestRound is the latest round the responder knows of.
	LatestRound *QuorumRound `canoto:"pointer,2" json:",omitempty"`
	// LatestSeq is the latest finalized sequence the responder knows of.
	LatestSeq *QuorumRound `canoto:"pointer,3" json:",omitempty"`

	canotoData canotoData_ReplicationResponse
}

// BlockDigestRequest asks for the block with the given sequence and digest.
// Simplex uses it to fetch a block for a round that may have equivocated.
type BlockDigestRequest struct {
	Seq    uint64 `canoto:"uint,1"        json:",omitempty"`
	Digest Digest `canoto:"fixed bytes,2" json:",omitzero"`

	canotoData canotoData_BlockDigestRequest
}

// AuxiliaryInfo is application data for an epoch change.
type AuxiliaryInfo struct {
	// Epoch is the epoch this data is for.
	Epoch uint64 `canoto:"uint,1" json:",omitempty"`
	// Version identifies the application.
	Version uint32 `canoto:"uint,2" json:",omitempty"`
	// Data is opaque to Simplex.
	Data []byte `canoto:"bytes,3" json:",omitempty"`

	canotoData canotoData_AuxiliaryInfo
}

// ValidatorSetApproval is a validator's approval of an epoch transition.
type ValidatorSetApproval struct {
	NodeID        []byte `canoto:"bytes,1" json:",omitempty"`
	AuxInfoDigest []byte `canoto:"bytes,2" json:",omitempty"`
	PChainHeight  uint64 `canoto:"uint,3"  json:",omitempty"`
	Signature     []byte `canoto:"bytes,4" json:",omitempty"`

	canotoData canotoData_ValidatorSetApproval
}

// QuorumRound is a block with the certificates for its round.
type QuorumRound struct {
	Block             []byte             `canoto:"bytes,1"   json:",omitempty"`
	Notarization      *QuorumCertificate `canoto:"pointer,2" json:",omitempty"`
	EmptyNotarization *EmptyNotarization `canoto:"pointer,3" json:",omitempty"`
	Finalization      *QuorumCertificate `canoto:"pointer,4" json:",omitempty"`

	canotoData canotoData_QuorumRound
}

func jsonString(m any) string {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Sprintf("<unprintable %T: %v>", m, err)
	}

	return string(b)
}
