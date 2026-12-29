// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package common_test

import (
	"errors"
	"testing"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	. "github.com/ava-labs/avalanchego/graft/simplex/testutil"
	. "github.com/ava-labs/avalanchego/graft/simplex/testutil/ids"

	"github.com/stretchr/testify/require"
)

var errorSigAggregation = errors.New("signature error")

func TestNewNotarization(t *testing.T) {
	l := MakeLogger(t, 1)
	testBlock := &TestBlock{}
	tests := []struct {
		name                 string
		votesForCurrentRound map[common.NodeID]*common.Vote
		block                common.VerifiedBlock
		expectError          error
		signatureAggregator  common.SignatureAggregator
		expectedSigners      []common.NodeID
	}{
		{
			name: "valid notarization",
			votesForCurrentRound: func() map[common.NodeID]*common.Vote {
				votes := make(map[common.NodeID]*common.Vote)
				nodeIds := ShortIDs(5)
				for _, nodeId := range nodeIds {
					vote, err := NewTestVote(testBlock, nodeId)
					require.NoError(t, err)
					votes[nodeId] = vote
				}
				return votes
			}(),
			block:               testBlock,
			signatureAggregator: &TestSignatureAggregator{},
			expectError:         nil,
			expectedSigners:     ShortIDs(5),
		},
		{
			name: "diverging votes",
			votesForCurrentRound: func() map[common.NodeID]*common.Vote {
				votes := make(map[common.NodeID]*common.Vote)
				nodeIds := ShortIDs(5)
				for _, nodeId := range nodeIds {
					vote, err := NewTestVote(testBlock, nodeId)
					require.NoError(t, err)
					votes[nodeId] = vote
				}
				votes[ShortID(2)].Vote.Digest[0]++ // Diverging vote
				return votes
			}(),
			block:               testBlock,
			signatureAggregator: &TestSignatureAggregator{},
			expectError:         nil,
			expectedSigners:     []common.NodeID{ShortID(1), ShortID(3), ShortID(4), ShortID(5)},
		},
		{
			name:                 "no votes",
			votesForCurrentRound: map[common.NodeID]*common.Vote{},
			block:                testBlock,
			signatureAggregator:  &TestSignatureAggregator{},
			expectError:          common.ErrorNoVotes,
		},
		{
			name: "error aggregating",
			votesForCurrentRound: func() map[common.NodeID]*common.Vote {
				votes := make(map[common.NodeID]*common.Vote)
				nodeIds := ShortIDs(5)
				for _, nodeId := range nodeIds {
					vote, err := NewTestVote(testBlock, nodeId)
					require.NoError(t, err)
					votes[nodeId] = vote
				}
				return votes
			}(),
			block:               testBlock,
			signatureAggregator: &TestSignatureAggregator{Err: errorSigAggregation},
			expectError:         errorSigAggregation,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			notarization, err := common.NewNotarization(l, tt.signatureAggregator, tt.votesForCurrentRound, tt.block.BlockHeader(), common.NodeIDs(ShortIDs(5)).EqualWeightedNodes())
			require.ErrorIs(t, err, tt.expectError, "expected error, got nil")

			if tt.expectError == nil {
				signers := notarization.QC.Signers()
				require.Equal(t, tt.expectedSigners, signers)

				for i, signer := range signers[1:] {
					require.Negative(t, signers[i].Compare(signer), "signers not in order")
				}
			}
		})
	}

}

// TestNoValidators tests that a notarization and a finalization cannot be created without a validator set.
func TestNoValidators(t *testing.T) {
	block := &TestBlock{}
	aggregator := &TestSignatureAggregator{}

	vote, err := NewTestVote(block, ShortID(1))
	require.NoError(t, err)
	votes := map[common.NodeID]*common.Vote{ShortID(1): vote}

	_, err = common.NewNotarization(MakeLogger(t, 1), aggregator, votes, block.BlockHeader(), nil)
	require.ErrorIs(t, err, common.ErrorNoValidators)

	finalizeVotes := []*common.FinalizeVote{NewTestFinalizeVote(t, block, ShortID(1))}
	_, err = common.NewFinalization(aggregator, finalizeVotes, nil)
	require.ErrorIs(t, err, common.ErrorNoValidators)
}

func TestNewFinalization(t *testing.T) {
	tests := []struct {
		name                 string
		finalizeVotes        []*common.FinalizeVote
		signatureAggregator  common.SignatureAggregator
		expectedFinalization *common.ToBeSignedFinalization
		expectedQC           *common.QuorumCertificate
		expectError          error
	}{
		{
			name: "valid finalizations in order",
			finalizeVotes: []*common.FinalizeVote{
				NewTestFinalizeVote(t, &TestBlock{}, ShortID(1)),
				NewTestFinalizeVote(t, &TestBlock{}, ShortID(2)),
				NewTestFinalizeVote(t, &TestBlock{}, ShortID(3)),
			},
			signatureAggregator:  &TestSignatureAggregator{},
			expectedFinalization: &NewTestFinalizeVote(t, &TestBlock{}, ShortID(1)).Finalization,
			expectError:          nil,
		},
		{
			name: "unsorted finalizations",
			finalizeVotes: []*common.FinalizeVote{
				NewTestFinalizeVote(t, &TestBlock{}, ShortID(3)),
				NewTestFinalizeVote(t, &TestBlock{}, ShortID(1)),
				NewTestFinalizeVote(t, &TestBlock{}, ShortID(2)),
			},
			signatureAggregator:  &TestSignatureAggregator{},
			expectedFinalization: &NewTestFinalizeVote(t, &TestBlock{}, ShortID(1)).Finalization,
			expectError:          nil,
		},
		{
			name: "finalizations with different digests",
			finalizeVotes: []*common.FinalizeVote{
				NewTestFinalizeVote(t, &TestBlock{Digest: common.Digest{1}}, ShortID(1)),
				NewTestFinalizeVote(t, &TestBlock{Digest: common.Digest{2}}, ShortID(2)),
				NewTestFinalizeVote(t, &TestBlock{Digest: common.Digest{3}}, ShortID(3)),
			},
			signatureAggregator: &TestSignatureAggregator{},
			expectError:         common.ErrorInvalidFinalizationDigest,
		},
		{
			name: "signature aggregator errors",
			finalizeVotes: []*common.FinalizeVote{
				NewTestFinalizeVote(t, &TestBlock{}, ShortID(1)),
			},
			signatureAggregator: &TestSignatureAggregator{Err: errorSigAggregation},
			expectError:         errorSigAggregation,
		},
		{
			name:                "no votes",
			finalizeVotes:       []*common.FinalizeVote{},
			signatureAggregator: &TestSignatureAggregator{},
			expectError:         common.ErrorNoVotes,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			finalization, err := common.NewFinalization(tt.signatureAggregator, tt.finalizeVotes, common.NodeIDs(ShortIDs(5)).EqualWeightedNodes())
			require.ErrorIs(t, err, tt.expectError, "expected error, got nil")

			if tt.expectError == nil {
				require.Equal(t, finalization.Finalization.Digest, tt.expectedFinalization.Digest, "digests not correct")

				signers := finalization.QC.Signers()
				require.Equal(t, len(signers), len(tt.finalizeVotes), "unexpected amount of signers")

				// ensure the qc signers are in order
				for i, signer := range signers[1:] {
					require.Negative(t, signers[i].Compare(signer), "signers not in order")
				}
			}
		})
	}
}
