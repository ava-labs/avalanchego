// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package metadata

import (
	"bytes"
	"slices"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
)

//go:generate go run github.com/StephenButtolph/canoto/canoto encoding.go

// StateMachineMetadata defines the metadata that the StateMachine uses to transition between epochs,
// and maintain ICM epoch information.
type StateMachineMetadata struct {
	// SimplexEpochInfo is the metadata that the StateMachine uses for its own epoching.
	SimplexEpochInfo SimplexEpochInfo `canoto:"value,1"`
	// SimplexProtocolMetadata is the metadata that Simplex uses for its protocol, such as sequence and round number.
	SimplexProtocolMetadata common.ProtocolMetadata `canoto:"value,2"`
	// SimplexBlacklist is the metadata that Simplex uses to keep track of blacklisted nodes.
	// Blacklisted nodes do not become leaders.
	SimplexBlacklist common.Blacklist `canoto:"value,3"`
	// PChainHeight is the P-Chain height that the StateMachine sampled at the time of building the block.
	// It's used for ICM epoching, not for Simplex epoching.
	// For Simplex epoching, the P-Chain height that matters is the PChainReferenceHeight in the SimplexEpochInfo.
	PChainHeight uint64 `canoto:"uint,4"`
	// Timestamp is the time when the block is being built, in milliseconds since Unix epoch.
	Timestamp uint64 `canoto:"uint,5"`
	// ICMEpochInfo is the metadata that the StateMachine uses for ICM epoching.
	ICMEpochInfo ICMEpochInfo `canoto:"value,6"`
	// AuxiliaryInfoBatch is application-specific information that the StateMachine doesn't need to understand,
	// but can be used by applications that care about epoch changes, such as distributed key generation.
	AuxiliaryInfoBatch *AuxiliaryInfoBatch `canoto:"pointer,7"`

	canotoData canotoData_StateMachineMetadata
}

// Clone returns a shallow copy of the metadata, skipping the canoto caches
// so it is safe to call while the original is being marshaled.
func (smm *StateMachineMetadata) Clone() StateMachineMetadata {
	return StateMachineMetadata{
		SimplexEpochInfo:        smm.SimplexEpochInfo.Clone(),
		SimplexProtocolMetadata: smm.SimplexProtocolMetadata.Clone(),
		SimplexBlacklist:        smm.SimplexBlacklist.Clone(),
		PChainHeight:            smm.PChainHeight,
		Timestamp:               smm.Timestamp,
		ICMEpochInfo:            smm.ICMEpochInfo.Clone(),
		AuxiliaryInfoBatch:      smm.AuxiliaryInfoBatch.Clone(),
	}
}

// ICMEpochInfo is the ICM epoch information that is maintained by the StateMachine and used for the ICM protocol.
// The StateMachine maintains this information identically to how the proposerVM maintains it, and it does so by
// building the ICMEpochInput and then passing it into the StateMachine's ComputeICMEpoch function.
type ICMEpochInfo struct {
	// EpochStartTime is the Unix timestamp when this ICM epoch started.
	EpochStartTime uint64 `canoto:"uint,1"`
	// EpochNumber is the sequential identifier of this ICM epoch.
	EpochNumber uint64 `canoto:"uint,2"`
	// PChainEpochHeight is the P-chain height associated with this ICM epoch.
	PChainEpochHeight uint64 `canoto:"uint,3"`

	canotoData canotoData_ICMEpochInfo
}

// Clone returns a copy of the ICMEpochInfo, skipping the canoto cache
// so it is safe to call while the original is being marshaled.
func (ei *ICMEpochInfo) Clone() ICMEpochInfo {
	return ICMEpochInfo{
		EpochStartTime:    ei.EpochStartTime,
		EpochNumber:       ei.EpochNumber,
		PChainEpochHeight: ei.PChainEpochHeight,
	}
}

// SimplexEpochInfo is metadata used by the StateMachine.
type SimplexEpochInfo struct {
	// PChainReferenceHeight is the P-Chain height that the StateMachine uses as a reference for the current epoch.
	// The validator set is determined based on the validators on the P-Chain at the PChainReferenceHeight.
	PChainReferenceHeight uint64 `canoto:"uint,1"`
	// PrevSealingBlockHash is the hash of the sealing block of the previous epoch.
	// It is set to the hash of the zero block in the first epoch, and in subsequent epochs it is set to be
	// the hash of the sealing block of the previous epoch.
	// This is used to be able to quickly fetch and verify the sealing blocks without having to retrieve the interleaving blocks,
	// which allows to bootstrap the public keys of the validator set for each epoch before fully syncing the interleaving blocks.
	PrevSealingBlockHash common.Digest `canoto:"fixed bytes,2"`
	// NextPChainReferenceHeight is the P-Chain height that the StateMachine uses as a reference for the next epoch.
	// When the NextPChainReferenceHeight is > 0, it means the StateMachine is on its way to transition to a new epoch
	// in which the validator set will be based on the given P-chain height.
	// It sets the PChainReferenceHeight for the next epoch.
	NextPChainReferenceHeight uint64 `canoto:"uint,3"`
	// PrevVMBlockSeq is the block sequence of the previous block that has a VM block (inner block).
	// This is used to know on which VM block to build the next block.
	PrevVMBlockSeq uint64 `canoto:"uint,4"`
	// BlockValidationDescriptor is the metadata that describes the validator set of the next epoch.
	// It is only set in the sealing block and zero block, and nil in all other blocks.
	BlockValidationDescriptor *BlockValidationDescriptor `canoto:"pointer,5"`
	// NextEpochApprovals is the metadata that contains the approvals from validators for the next epoch.
	// It is set only in the sealing block and the blocks preceding it starting from a block that has a NextPChainReferenceHeight set.
	NextEpochApprovals *NextEpochApprovals `canoto:"pointer,6"`
	// SealingBlockSeq is the block sequence of the sealing block of the current epoch.
	// It defines the validator set of the next epoch.
	// It is set once the first Telock is built and is copied over to subsequent Telocks.
	SealingBlockSeq uint64 `canoto:"uint,7"`
	// PrevVMBlockDigest is the digest of the VM block (inner block) of the block at [PrevVMBlockSeq].
	// It is the digest of the inner block, not of the Simplex block that wraps it.
	// If this block has an inner block, the inner block's parent must be the VM block with this digest.
	PrevVMBlockDigest common.Digest `canoto:"fixed bytes,8"`

	canotoData canotoData_SimplexEpochInfo
}

// Clone returns a shallow copy of the SimplexEpochInfo, skipping the canoto cache
// so it is safe to call while the original is being marshaled.
func (sei *SimplexEpochInfo) Clone() SimplexEpochInfo {
	return SimplexEpochInfo{
		PChainReferenceHeight:     sei.PChainReferenceHeight,
		PrevSealingBlockHash:      sei.PrevSealingBlockHash,
		NextPChainReferenceHeight: sei.NextPChainReferenceHeight,
		PrevVMBlockSeq:            sei.PrevVMBlockSeq,
		BlockValidationDescriptor: sei.BlockValidationDescriptor.Clone(),
		NextEpochApprovals:        sei.NextEpochApprovals.Clone(),
		SealingBlockSeq:           sei.SealingBlockSeq,
		PrevVMBlockDigest:         sei.PrevVMBlockDigest,
	}
}

func (sei *SimplexEpochInfo) IsZero() bool {
	var zero SimplexEpochInfo
	return sei.Equal(&zero)
}

func (sei *SimplexEpochInfo) Equal(other *SimplexEpochInfo) bool {
	if sei == nil {
		return other == nil
	}
	if other == nil {
		return false
	}
	if sei.BlockValidationDescriptor == nil && other.BlockValidationDescriptor != nil {
		return false
	}
	if sei.BlockValidationDescriptor != nil && other.BlockValidationDescriptor == nil {
		return false
	}
	if sei.NextEpochApprovals == nil && other.NextEpochApprovals != nil {
		return false
	}
	if sei.NextEpochApprovals != nil && other.NextEpochApprovals == nil {
		return false
	}

	if sei.PChainReferenceHeight != other.PChainReferenceHeight ||
		sei.NextPChainReferenceHeight != other.NextPChainReferenceHeight ||
		sei.PrevVMBlockSeq != other.PrevVMBlockSeq || sei.SealingBlockSeq != other.SealingBlockSeq {
		return false
	}
	if sei.PrevSealingBlockHash != other.PrevSealingBlockHash {
		return false
	}
	if sei.PrevVMBlockDigest != other.PrevVMBlockDigest {
		return false
	}
	if sei.BlockValidationDescriptor != nil && !sei.BlockValidationDescriptor.Equals(other.BlockValidationDescriptor) {
		return false
	}
	if sei.NextEpochApprovals != nil && !sei.NextEpochApprovals.Equals(other.NextEpochApprovals) {
		return false
	}
	return true
}

// NextState returns the state used to build (or verify) the block that follows the one
// described by the metadata.
func (smm *StateMachineMetadata) NextState() state {
	sei := &smm.SimplexEpochInfo

	// No Simplex epoch has started yet: the next block is the first one built by Simplex.
	if smm.SimplexProtocolMetadata.Epoch == 0 {
		return stateFirstSimplexBlock
	}

	// No epoch transition in progress, so the next block is a normal in-epoch block.
	if sei.NextPChainReferenceHeight == 0 {
		return stateBuildBlockNormalOp
	}

	// If NextPChainReferenceHeight > 0, then an epoch transition is in progress.
	// An epoch is sealed if
	//   - SealingBlockSeq > 0: SimplexEpochInfo describes a Telock.
	//   - BlockValidationDescriptor != nil: SimplexEpochInfo describes the sealing block itself.
	if sei.SealingBlockSeq > 0 || sei.BlockValidationDescriptor != nil {
		return stateBuildBlockEpochSealed
	}

	// NextPChainReferenceHeight > 0 but the epoch is not yet sealed: we are still
	// collecting validator approvals for the next epoch.
	return stateBuildCollectingApprovals
}

type NodePKMapping struct {
	NodeID EncodedNodeID `canoto:"value,1"`
	PubKey []byte        `canoto:"bytes,2"`
	Weight uint64        `canoto:"uint,3"`

	canotoData canotoData_NodePKMapping
}

func (nm *NodePKMapping) Clone() NodePKMapping {
	var cloned NodePKMapping
	cloned.NodeID = nm.NodeID.Clone()
	cloned.PubKey = make([]byte, len(nm.PubKey))
	copy(cloned.PubKey, nm.PubKey)
	cloned.Weight = nm.Weight
	return cloned
}

func (nm *NodePKMapping) Equals(other *NodePKMapping) bool {
	if !nm.NodeID.Equals(other.NodeID) {
		return false
	}
	if !slices.Equal(nm.PubKey, other.PubKey) {
		return false
	}
	if nm.Weight != other.Weight {
		return false
	}
	return true
}

type BlockValidationDescriptor struct {
	AggregatedMembership AggregatedMembership `canoto:"value,1"`

	canotoData canotoData_BlockValidationDescriptor
}

func (bvd *BlockValidationDescriptor) Clone() *BlockValidationDescriptor {
	if bvd == nil {
		return nil
	}
	aggregatedMembership := make([]NodePKMapping, 0, len(bvd.AggregatedMembership.Members))
	for i := range bvd.AggregatedMembership.Members {
		aggregatedMembership = append(aggregatedMembership, bvd.AggregatedMembership.Members[i].Clone())
	}
	return &BlockValidationDescriptor{
		AggregatedMembership: AggregatedMembership{
			Members: aggregatedMembership,
		},
	}
}

func (bvd *BlockValidationDescriptor) Equals(other *BlockValidationDescriptor) bool {
	if bvd == nil && other == nil {
		return true
	}
	if bvd == nil || other == nil {
		return false
	}
	return bvd.AggregatedMembership.Equals(other.AggregatedMembership.Members)
}

type AggregatedMembership struct {
	Members []NodePKMapping `canoto:"repeated value,1"`

	canotoData canotoData_AggregatedMembership
}

func (c *AggregatedMembership) Equals(members []NodePKMapping) bool {
	if len(c.Members) != len(members) {
		return false
	}

	for i := range c.Members {
		if !c.Members[i].Equals(&members[i]) {
			return false
		}
	}
	return true
}

type NextEpochApprovals struct {
	Signatures []EncodedSignature `canoto:"repeated value,1"`

	canotoData canotoData_NextEpochApprovals
}

func (nea *NextEpochApprovals) Clone() *NextEpochApprovals {
	if nea == nil {
		return nil
	}
	cloned := &NextEpochApprovals{
		Signatures: make([]EncodedSignature, len(nea.Signatures)),
	}
	for i, sig := range nea.Signatures {
		cloned.Signatures[i] = sig.Clone()
	}
	return cloned
}

func (nea *NextEpochApprovals) Equals(other *NextEpochApprovals) bool {
	if nea == nil && other == nil {
		return true
	}
	if nea == nil || other == nil {
		return false
	}
	return slices.EqualFunc(nea.Signatures, other.Signatures, func(a, b EncodedSignature) bool {
		return a.Equals(b)
	})
}

type NodePKMappings []NodePKMapping

func (nms NodePKMappings) PublicKeys() []common.PublicKeyBytes {
	publicKeys := make([]common.PublicKeyBytes, len(nms))
	for i := range nms {
		nm := &nms[i]
		publicKeys[i] = nm.PubKey
	}
	return publicKeys
}

func (nms NodePKMappings) Nodes() common.Nodes {
	nodeWeights := make(common.Nodes, len(nms))
	for i := range nms {
		nbm := &nms[i]
		nodeWeights[i] = common.Node{
			Id:     nbm.NodeID.ToNodeID(),
			Weight: nbm.Weight,
			PK:     nbm.PubKey[:],
		}
	}
	return nodeWeights
}

// NodeIDs returns the NodeIDs of the mappings.
func (nms NodePKMappings) NodeIDs() []common.NodeID {
	nodeIDs := make([]common.NodeID, len(nms))
	for i := range nms {
		nodeIDs[i] = nms[i].NodeID.ToNodeID()
	}
	return nodeIDs
}

func (nms NodePKMappings) PublicKeysByNodeID() map[common.NodeID]common.PublicKeyBytes {
	result := make(map[common.NodeID]common.PublicKeyBytes, len(nms))
	for i := range nms {
		result[nms[i].NodeID.ToNodeID()] = nms[i].PubKey
	}
	return result
}

func (nms NodePKMappings) Has(nodeID common.NodeID) bool {
	for i := range nms {
		if nms[i].NodeID.ToNodeID() == nodeID {
			return true
		}
	}
	return false
}

func (nms NodePKMappings) Clone() NodePKMappings {
	cloned := make(NodePKMappings, len(nms))
	for i := range nms {
		cloned[i] = nms[i].Clone()
	}
	return cloned
}

func (nms NodePKMappings) Equal(other NodePKMappings) bool {
	if len(nms) != len(other) {
		return false
	}

	nbmsClone := nms.Clone()
	otherClone := other.Clone()

	slices.SortFunc(nbmsClone, func(a, b NodePKMapping) int {
		return a.NodeID.Compare(b.NodeID)
	})

	slices.SortFunc(otherClone, func(a, b NodePKMapping) int {
		return a.NodeID.Compare(b.NodeID)
	})

	for i := range nbmsClone {
		if !nbmsClone[i].Equals(&otherClone[i]) {
			return false
		}
	}
	return true
}

type ValidatorSetApprovals []common.ValidatorSetApproval

func (vsa ValidatorSetApprovals) Filter(f func(common.ValidatorSetApproval, common.Logger) bool, logger common.Logger) ValidatorSetApprovals {
	result := make(ValidatorSetApprovals, 0, len(vsa))
	for _, v := range vsa {
		if f(v, logger) {
			result = append(result, v)
		}
	}
	return result
}

func (vsa ValidatorSetApprovals) UniqueByNodeID() ValidatorSetApprovals {
	seen := make(map[common.NodeID]struct{})
	result := make(ValidatorSetApprovals, 0, len(vsa))
	for _, v := range vsa {
		if _, exists := seen[v.NodeID]; !exists {
			seen[v.NodeID] = struct{}{}
			result = append(result, v)
		}
	}
	return result
}

// AuxiliaryInfoBatch is a batch of AuxiliaryInfos to be included in a block
type AuxiliaryInfoBatch struct {
	// data represents the to-be appended auxiliary information
	data []common.AuxiliaryInfo `canoto:"repeated value,1"`
	// PrevAuxInfoSeq is a sequence number that applications can use to find previous AuxiliaryInfo in the chain.
	// It is zero if this is the first AuxiliaryInfoBatch for this epoch.
	PrevAuxInfoSeq uint64 `canoto:"uint,2"`

	canotoData canotoData_AuxiliaryInfoBatch
}

// Clone returns a copy of the batch.
func (ai *AuxiliaryInfoBatch) Clone() *AuxiliaryInfoBatch {
	if ai == nil {
		return nil
	}
	cloned := &AuxiliaryInfoBatch{
		PrevAuxInfoSeq: ai.PrevAuxInfoSeq,
	}
	if ai.data != nil {
		cloned.data = make([]common.AuxiliaryInfo, len(ai.data))
		for i := range ai.data {
			cloned.data[i] = ai.data[i].Clone()
		}
	}
	return cloned
}

func (ai *AuxiliaryInfoBatch) IsZero() bool {
	var zero AuxiliaryInfoBatch
	return ai.Equal(&zero)
}

func (ai *AuxiliaryInfoBatch) Equal(a *AuxiliaryInfoBatch) bool {
	if ai == nil {
		return a == nil
	}
	if a == nil {
		return false
	}
	if ai.PrevAuxInfoSeq != a.PrevAuxInfoSeq || len(ai.data) != len(a.data) {
		return false
	}
	for i := range ai.data {
		if ai.data[i].Version != a.data[i].Version || !bytes.Equal(ai.data[i].Data, a.data[i].Data) {
			return false
		}
	}
	return true
}

// EncodedSignature is a representation of a signature.
// It includes the node ID of the signer and the signature itself as EncodedCryptoMaterial.
type EncodedSignature struct {
	NodeID                EncodedNodeID `canoto:"value,1"`
	EncodedCryptoMaterial `canoto:"value,2"`

	canotoData canotoData_EncodedSignature
}

// Clone returns a deep copy of the EncodedSignature without the cached serialization data.
func (sig *EncodedSignature) Clone() EncodedSignature {
	return EncodedSignature{
		NodeID: sig.NodeID.Clone(),
		EncodedCryptoMaterial: EncodedCryptoMaterial{
			Type:  sig.Type,
			Bytes: slices.Clone(sig.Bytes),
		},
	}
}

// Equals returns whether both signatures hold the same signer, type and bytes.
// It must be used instead of == because == also compares the cached serialization data.
func (sig *EncodedSignature) Equals(other EncodedSignature) bool {
	return sig.NodeID.Equals(other.NodeID) && sig.Type == other.Type && bytes.Equal(sig.Bytes, other.Bytes)
}

type EncodedSignatures []EncodedSignature

func (sig EncodedSignatures) Signers() EncodedNodeIDs {
	result := make([]EncodedNodeID, 0, len(sig))
	for _, s := range sig {
		result = append(result, s.NodeID.Clone())
	}
	return result
}

type KeyType uint8

const (
	KeyTypeUndefined KeyType = iota
	KeyTypeBLS
)

// EncodedCryptoMaterial is a generic representation of cryptographic material (e.g., public keys, signatures).
type EncodedCryptoMaterial struct {
	// Type is the type of the key or signature.
	Type  KeyType `canoto:"uint,1"`
	Bytes []byte  `canoto:"bytes,2"`

	canotoData canotoData_EncodedCryptoMaterial
}

// EncodedPublicKey is a representation of a public key.
type EncodedPublicKey EncodedCryptoMaterial

func (pk *EncodedPublicKey) UnmarshalCanoto(bytes []byte) error {
	return (*EncodedCryptoMaterial)(pk).UnmarshalCanoto(bytes)
}

func (pk *EncodedPublicKey) MarshalCanoto() []byte {
	cm := EncodedCryptoMaterial(*pk)
	return cm.MarshalCanoto()
}

type EncodedNodeID struct {
	ShortID ids.ShortID `canoto:"fixed bytes,1"`
	LongID  [32]byte    `canoto:"fixed bytes,2"`

	canotoData canotoData_EncodedNodeID
}

// NewEncodedNodeID converts a [common.NodeID] to its serializable form.
func NewEncodedNodeID(nodeID common.NodeID) EncodedNodeID {
	return EncodedNodeID{
		ShortID: nodeID.ShortID,
		LongID:  nodeID.LongID,
	}
}

// ToNodeID converts the serializable form back to a [common.NodeID].
func (nodeID *EncodedNodeID) ToNodeID() common.NodeID {
	return common.NodeID{
		ShortID: nodeID.ShortID,
		LongID:  nodeID.LongID,
	}
}

// Equals returns whether both IDs hold the same ShortID and LongID.
// It must be used instead of == because == also compares the cached serialization data.
func (nodeID *EncodedNodeID) Equals(other EncodedNodeID) bool {
	return nodeID.ShortID == other.ShortID && nodeID.LongID == other.LongID
}

// Compare orders by LongID first and then by ShortID, like [common.NodeID.Compare].
func (nodeID *EncodedNodeID) Compare(other EncodedNodeID) int {
	return nodeID.ToNodeID().Compare(other.ToNodeID())
}

// Clone returns a copy of the EncodedNodeID without the cached serialization data.
func (nodeID *EncodedNodeID) Clone() EncodedNodeID {
	return EncodedNodeID{
		ShortID: nodeID.ShortID,
		LongID:  nodeID.LongID,
	}
}

type EncodedNodeIDs []EncodedNodeID

// Contains returns true if all node IDs in nodeIDs2 are present in nodeIDs.
func (nodeIDs EncodedNodeIDs) Contains(nodeIDs2 EncodedNodeIDs) bool {
	// nodeIDs2 ⊆ nodeIDs  ⟺ ∀ n2 ∈ nodeIDs2 : n2 ∈ nodeIDs ⟺ ¬∃ n2 ∈ nodeIDs2 : n2 ∉ nodeIDs

	nodeIDsSet := nodeIDs.asSet()

	return !slices.ContainsFunc(nodeIDs2, func(n2 EncodedNodeID) bool { // ¬∃ n2 ∈ nodeIDs2:
		_, exists := nodeIDsSet[n2.ToNodeID()]
		return !exists // n2 ∉ nodeIDs
	})
}

func (nodeIDs EncodedNodeIDs) asSet() map[common.NodeID]struct{} {
	nodeIDsSet := make(map[common.NodeID]struct{}, len(nodeIDs))
	for _, n := range nodeIDs {
		nodeIDsSet[n.ToNodeID()] = struct{}{}
	}
	return nodeIDsSet
}

func (nodeIDs EncodedNodeIDs) ToNodeIDs() common.NodeIDs {
	result := make(common.NodeIDs, 0, len(nodeIDs))
	for _, n := range nodeIDs {
		result = append(result, n.ToNodeID())
	}
	return result
}
