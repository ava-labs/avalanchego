// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package metadata

import (
	"errors"
	"testing"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/graft/simplex/testutil"
	"github.com/stretchr/testify/require"
)

func makeNodeID(seed byte) common.NodeID {
	var n common.NodeID
	n.ShortID[0] = seed
	return n
}

func makeValidators(n int) NodePKMappings {
	vdrs := make(NodePKMappings, n)
	for i := 0; i < n; i++ {
		vdrs[i] = NodePKMapping{
			NodeID: NewEncodedNodeID(makeNodeID(byte(i + 1))),
			PubKey: []byte{byte(i + 1)},
			Weight: 1,
		}
	}
	return vdrs
}

func TestApprovalStoreHandleApproval(t *testing.T) {
	for _, tc := range []struct {
		name       string
		validators int
		sigErr     error
		// approvals are handed to the store in order; node i is makeNodeID(i+1) from makeValidators.
		approvals []common.ValidatorSetApproval
		// expected indexes the approvals above that Approvals() should return afterwards, in any order.
		expected []int
	}{
		{
			name:       "approval from unknown node is dropped",
			validators: 3,
			approvals: []common.ValidatorSetApproval{
				{NodeID: makeNodeID(99), PChainHeight: 1, Signature: signApproval(makeNodeID(99), 1, common.Digest{})},
			},
		},
		{
			name:       "approval with invalid signature is dropped",
			validators: 3,
			sigErr:     errors.New("bad sig"),
			approvals: []common.ValidatorSetApproval{
				{NodeID: makeNodeID(1), PChainHeight: 1, Signature: signApproval(makeNodeID(1), 1, common.Digest{})},
			},
		},
		{
			name:       "approval signed over a different P-chain height is dropped",
			validators: 3,
			approvals: []common.ValidatorSetApproval{
				{NodeID: makeNodeID(1), PChainHeight: 7, Signature: signApproval(makeNodeID(1), 8, common.Digest{})},
			},
		},
		{
			name:       "approval signed over a different aux info digest is dropped",
			validators: 3,
			approvals: []common.ValidatorSetApproval{
				{NodeID: makeNodeID(1), PChainHeight: 7, AuxInfoDigest: common.Digest{0xAA}, Signature: signApproval(makeNodeID(1), 7, common.Digest{0xBB})},
			},
		},
		{
			name:       "valid approval is stored",
			validators: 3,
			approvals: []common.ValidatorSetApproval{
				{NodeID: makeNodeID(1), PChainHeight: 7, Signature: signApproval(makeNodeID(1), 7, common.Digest{})},
			},
			expected: []int{0},
		},
		{
			name:       "duplicate approval is stored once",
			validators: 3,
			approvals: []common.ValidatorSetApproval{
				{NodeID: makeNodeID(1), PChainHeight: 7, Signature: signApproval(makeNodeID(1), 7, common.Digest{})},
				{NodeID: makeNodeID(1), PChainHeight: 7, Signature: signApproval(makeNodeID(1), 7, common.Digest{})},
			},
			expected: []int{1},
		},
		{
			name:       "latest approval from a node replaces the earlier one",
			validators: 3,
			approvals: []common.ValidatorSetApproval{
				{NodeID: makeNodeID(1), PChainHeight: 7, AuxInfoDigest: common.Digest{0xAA}, Signature: signApproval(makeNodeID(1), 7, common.Digest{0xAA})},
				{NodeID: makeNodeID(1), PChainHeight: 8, AuxInfoDigest: common.Digest{0xBB}, Signature: signApproval(makeNodeID(1), 8, common.Digest{0xBB})},
			},
			expected: []int{1},
		},
		{
			name:       "approvals from different nodes coexist",
			validators: 3,
			approvals: []common.ValidatorSetApproval{
				{NodeID: makeNodeID(1), PChainHeight: 7, Signature: signApproval(makeNodeID(1), 7, common.Digest{})},
				{NodeID: makeNodeID(2), PChainHeight: 7, Signature: signApproval(makeNodeID(2), 7, common.Digest{})},
				{NodeID: makeNodeID(3), PChainHeight: 7, Signature: signApproval(makeNodeID(3), 7, common.Digest{})},
			},
			expected: []int{0, 1, 2},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			as := NewApprovalStore(&signatureVerifier{err: tc.sigErr}, makeValidators(tc.validators), testutil.MakeLogger(t))
			for i := range tc.approvals {
				as.HandleApproval(&tc.approvals[i])
			}
			expected := make([]common.ValidatorSetApproval, 0, len(tc.expected))
			for _, i := range tc.expected {
				expected = append(expected, tc.approvals[i])
			}
			require.ElementsMatch(t, expected, []common.ValidatorSetApproval(as.Approvals()))
		})
	}
}
