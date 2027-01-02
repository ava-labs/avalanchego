// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package metadata

import (
	"testing"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/graft/simplex/testutil"
	. "github.com/ava-labs/avalanchego/graft/simplex/testutil/ids"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/stretchr/testify/require"
)

func TestSimplexEpochInfoIsZero(t *testing.T) {
	require.True(t, (&SimplexEpochInfo{}).IsZero())
	require.False(t, (&SimplexEpochInfo{PChainReferenceHeight: 1}).IsZero())
}

func TestSimplexEpochInfoEqual(t *testing.T) {
	hash1 := common.Digest{1, 2, 3}
	hash2 := common.Digest{4, 5, 6}

	tests := []struct {
		name     string
		a        *SimplexEpochInfo
		b        *SimplexEpochInfo
		expected bool
	}{
		{
			name:     "first nil second nil",
			a:        nil,
			b:        nil,
			expected: true,
		},
		{
			name:     "first non-nil second nil",
			a:        &SimplexEpochInfo{},
			b:        nil,
			expected: false,
		},
		{
			name:     "first nil second non-nil (via nil receiver)",
			a:        nil,
			b:        &SimplexEpochInfo{},
			expected: false,
		},
		{
			name:     "both zero",
			a:        &SimplexEpochInfo{},
			b:        &SimplexEpochInfo{},
			expected: true,
		},
		{
			name: "equal with all fields",
			a: &SimplexEpochInfo{
				PChainReferenceHeight:     10,
				PrevSealingBlockHash:      hash1,
				NextPChainReferenceHeight: 20,
				PrevVMBlockSeq:            5,
				PrevVMBlockDigest:         hash2,
				SealingBlockSeq:           15,
			},
			b: &SimplexEpochInfo{
				PChainReferenceHeight:     10,
				PrevSealingBlockHash:      hash1,
				NextPChainReferenceHeight: 20,
				PrevVMBlockSeq:            5,
				PrevVMBlockDigest:         hash2,
				SealingBlockSeq:           15,
			},
			expected: true,
		},
		{
			name:     "different PChainReferenceHeight",
			a:        &SimplexEpochInfo{PChainReferenceHeight: 1},
			b:        &SimplexEpochInfo{PChainReferenceHeight: 2},
			expected: false,
		},
		{
			name:     "different PrevSealingBlockHash",
			a:        &SimplexEpochInfo{PrevSealingBlockHash: hash1},
			b:        &SimplexEpochInfo{PrevSealingBlockHash: hash2},
			expected: false,
		},
		{
			name:     "different NextPChainReferenceHeight",
			a:        &SimplexEpochInfo{NextPChainReferenceHeight: 1},
			b:        &SimplexEpochInfo{NextPChainReferenceHeight: 2},
			expected: false,
		},
		{
			name:     "different PrevVMBlockSeq",
			a:        &SimplexEpochInfo{PrevVMBlockSeq: 1},
			b:        &SimplexEpochInfo{PrevVMBlockSeq: 2},
			expected: false,
		},
		{
			name:     "different PrevVMBlockDigest",
			a:        &SimplexEpochInfo{PrevVMBlockDigest: hash1},
			b:        &SimplexEpochInfo{PrevVMBlockDigest: hash2},
			expected: false,
		},
		{
			name:     "different SealingBlockSeq",
			a:        &SimplexEpochInfo{SealingBlockSeq: 1},
			b:        &SimplexEpochInfo{SealingBlockSeq: 2},
			expected: false,
		},
		{
			name: "with BlockValidationDescriptor equal",
			a: &SimplexEpochInfo{
				BlockValidationDescriptor: &BlockValidationDescriptor{
					AggregatedMembership: AggregatedMembership{
						Members: []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}},
					},
				},
			},
			b: &SimplexEpochInfo{
				BlockValidationDescriptor: &BlockValidationDescriptor{
					AggregatedMembership: AggregatedMembership{
						Members: []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}},
					},
				},
			},
			expected: true,
		},
		{
			name: "with BlockValidationDescriptor different",
			a: &SimplexEpochInfo{
				BlockValidationDescriptor: &BlockValidationDescriptor{
					AggregatedMembership: AggregatedMembership{
						Members: []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}},
					},
				},
			},
			b: &SimplexEpochInfo{
				BlockValidationDescriptor: &BlockValidationDescriptor{
					AggregatedMembership: AggregatedMembership{
						Members: []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(2)), Weight: 20}},
					},
				},
			},
			expected: false,
		},
		{
			name: "with NextEpochApprovals equal",
			a: &SimplexEpochInfo{
				NextEpochApprovals: &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 3, 4)}},
			},
			b: &SimplexEpochInfo{
				NextEpochApprovals: &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 3, 4)}},
			},
			expected: true,
		},
		{
			name: "with NextEpochApprovals different",
			a: &SimplexEpochInfo{
				NextEpochApprovals: &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 3, 4)}},
			},
			b: &SimplexEpochInfo{
				NextEpochApprovals: &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(5, 7, 8)}},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.a.Equal(tt.b))
		})
	}
}

func TestNodePKMappingEquals(t *testing.T) {
	tests := []struct {
		name     string
		a        NodePKMapping
		b        NodePKMapping
		expected bool
	}{
		{
			name:     "both zero",
			expected: true,
		},
		{
			name:     "equal with values",
			a:        NodePKMapping{NodeID: NewEncodedNodeID(common.NodeID{ShortID: ids.ShortID{1, 2, 3}}), PubKey: []byte{4, 5}, Weight: 100},
			b:        NodePKMapping{NodeID: NewEncodedNodeID(common.NodeID{ShortID: ids.ShortID{1, 2, 3}}), PubKey: []byte{4, 5}, Weight: 100},
			expected: true,
		},
		{
			name:     "different NodeID",
			a:        NodePKMapping{NodeID: NewEncodedNodeID(ShortID(1))},
			b:        NodePKMapping{NodeID: NewEncodedNodeID(ShortID(2))},
			expected: false,
		},
		{
			name:     "different PubKey",
			a:        NodePKMapping{PubKey: []byte{1}},
			b:        NodePKMapping{PubKey: []byte{2}},
			expected: false,
		},
		{
			name:     "different Weight",
			a:        NodePKMapping{Weight: 1},
			b:        NodePKMapping{Weight: 2},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.a.Equals(&tt.b))
		})
	}
}

func TestBlockValidationDescriptorEquals(t *testing.T) {
	tests := []struct {
		name     string
		a        *BlockValidationDescriptor
		b        *BlockValidationDescriptor
		expected bool
	}{
		{
			name:     "both nil",
			expected: true,
		},
		{
			name:     "first nil second non-nil",
			b:        &BlockValidationDescriptor{},
			expected: false,
		},
		{
			name:     "first non-nil second nil",
			a:        &BlockValidationDescriptor{},
			expected: false,
		},
		{
			name: "equal members",
			a: &BlockValidationDescriptor{
				AggregatedMembership: AggregatedMembership{
					Members: []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}},
				},
			},
			b: &BlockValidationDescriptor{
				AggregatedMembership: AggregatedMembership{
					Members: []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}},
				},
			},
			expected: true,
		},
		{
			name: "different members",
			a: &BlockValidationDescriptor{
				AggregatedMembership: AggregatedMembership{
					Members: []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}},
				},
			},
			b: &BlockValidationDescriptor{
				AggregatedMembership: AggregatedMembership{
					Members: []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(2)), Weight: 20}},
				},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.a.Equals(tt.b))
		})
	}
}

func TestAggregatedMembershipEquals(t *testing.T) {
	tests := []struct {
		name     string
		members  []NodePKMapping
		other    []NodePKMapping
		expected bool
	}{
		{
			name:     "both empty",
			expected: true,
		},
		{
			name:     "different lengths",
			members:  []NodePKMapping{{Weight: 1}},
			expected: false,
		},
		{
			name:     "equal",
			members:  []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1)), PubKey: []byte{2}, Weight: 3}},
			other:    []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1)), PubKey: []byte{2}, Weight: 3}},
			expected: true,
		},
		{
			name:     "different",
			members:  []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(1))}},
			other:    []NodePKMapping{{NodeID: NewEncodedNodeID(ShortID(2))}},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			am := &AggregatedMembership{Members: tt.members}
			require.Equal(t, tt.expected, am.Equals(tt.other))
		})
	}
}

func TestNextEpochApprovalsEquals(t *testing.T) {
	tests := []struct {
		name     string
		a        *NextEpochApprovals
		b        *NextEpochApprovals
		expected bool
	}{
		{
			name:     "both nil",
			expected: true,
		},
		{
			name:     "first nil second non-nil",
			b:        &NextEpochApprovals{},
			expected: false,
		},
		{
			name:     "first non-nil second nil",
			a:        &NextEpochApprovals{},
			expected: false,
		},
		{
			name:     "equal",
			a:        &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 3, 4)}},
			b:        &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 3, 4)}},
			expected: true,
		},
		{
			name:     "different signers",
			a:        &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 9)}},
			b:        &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(2, 9)}},
			expected: false,
		},
		{
			name:     "different Signature",
			a:        &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 1)}},
			b:        &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 2)}},
			expected: false,
		},
		{
			name: "different signature type",
			a:    &NextEpochApprovals{Signatures: []EncodedSignature{testApprovalSignature(1, 1)}},
			b: &NextEpochApprovals{Signatures: []EncodedSignature{{
				NodeID:                EncodedNodeID{ShortID: [20]byte{1}},
				EncodedCryptoMaterial: EncodedCryptoMaterial{Type: KeyTypeBLS, Bytes: []byte{1}},
			}}},
			expected: false,
		},
		{
			name:     "same approvers",
			a:        &NextEpochApprovals{Approvers: []EncodedNodeID{{ShortID: [20]byte{1}}}},
			b:        &NextEpochApprovals{Approvers: []EncodedNodeID{{ShortID: [20]byte{1}}}},
			expected: true,
		},
		{
			name:     "different approvers",
			a:        &NextEpochApprovals{Approvers: []EncodedNodeID{{ShortID: [20]byte{1}}}},
			b:        &NextEpochApprovals{Approvers: []EncodedNodeID{{ShortID: [20]byte{2}}}},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.a.Equals(tt.b))
		})
	}
}

func TestNextEpochApprovalsClone(t *testing.T) {
	original := &NextEpochApprovals{
		Signatures: []EncodedSignature{testApprovalSignature(1, 3, 4)},
		Approvers:  []EncodedNodeID{{ShortID: [20]byte{1}}, {ShortID: [20]byte{2}}},
	}
	cloned := original.Clone()
	require.True(t, original.Equals(cloned))

	// Mutating the clone must not affect the original.
	cloned.Approvers[0] = EncodedNodeID{ShortID: [20]byte{3}}
	require.False(t, original.Equals(cloned))
	require.Equal(t, EncodedNodeID{ShortID: [20]byte{1}}, original.Approvers[0])
}

func TestNodePKMappingsCompare(t *testing.T) {
	tests := []struct {
		name     string
		a        NodePKMappings
		b        NodePKMappings
		expected bool
	}{
		{
			name:     "both nil",
			expected: true,
		},
		{
			name:     "different lengths",
			a:        NodePKMappings{{Weight: 1}},
			expected: false,
		},
		{
			name:     "equal same order",
			a:        NodePKMappings{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}, {NodeID: NewEncodedNodeID(ShortID(2)), Weight: 20}},
			b:        NodePKMappings{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}, {NodeID: NewEncodedNodeID(ShortID(2)), Weight: 20}},
			expected: true,
		},
		{
			name:     "equal different order",
			a:        NodePKMappings{{NodeID: NewEncodedNodeID(ShortID(2)), Weight: 20}, {NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}},
			b:        NodePKMappings{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}, {NodeID: NewEncodedNodeID(ShortID(2)), Weight: 20}},
			expected: true,
		},
		{
			name:     "different values",
			a:        NodePKMappings{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 10}},
			b:        NodePKMappings{{NodeID: NewEncodedNodeID(ShortID(1)), Weight: 99}},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.a.Equal(tt.b))
		})
	}
}

func TestValidatorSetApprovalsFilter(t *testing.T) {
	logger := testutil.MakeLogger(t)
	approvals := ValidatorSetApprovals{
		{NodeID: ShortID(1), PChainHeight: 10},
		{NodeID: ShortID(2), PChainHeight: 20},
		{NodeID: ShortID(3), PChainHeight: 30},
	}

	filtered := approvals.Filter(func(v common.ValidatorSetApproval, _ common.Logger) bool {
		return v.PChainHeight > 15
	}, logger)
	require.Len(t, filtered, 2)
	require.Equal(t, uint64(20), filtered[0].PChainHeight)
	require.Equal(t, uint64(30), filtered[1].PChainHeight)

	// Filter all
	filtered = approvals.Filter(func(common.ValidatorSetApproval, common.Logger) bool {
		return false
	}, logger)
	require.Empty(t, filtered)
}
