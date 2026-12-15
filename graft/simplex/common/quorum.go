// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package common

// QuorumChecker decides whether a set of signers reaches the consensus thresholds of a validator set,
// taking the weight of each validator into account.
//
// It is the single source of truth for the thresholds used by the protocol,
// so that every component agrees on what a quorum is.
type QuorumChecker struct {
	weights     map[NodeID]uint64
	totalWeight uint64
}

// NewQuorumChecker creates a QuorumChecker for the given validator set.
func NewQuorumChecker(nodes []Node) *QuorumChecker {
	weights := make(map[NodeID]uint64, len(nodes))
	var totalWeight uint64
	for _, node := range nodes {
		weights[node.Id] = node.Weight
		totalWeight += node.Weight
	}
	return &QuorumChecker{
		weights:     weights,
		totalWeight: totalWeight,
	}
}

// TotalWeight returns the total weight of the validator set.
func (q *QuorumChecker) TotalWeight() uint64 {
	return q.totalWeight
}

// WeightOf returns the total weight of [signers].
// Duplicate signers are counted once, and signers outside the validator set carry no weight.
func (q *QuorumChecker) WeightOf(signers []NodeID) uint64 {
	seen := make(map[NodeID]struct{}, len(signers))
	var weight uint64
	for _, signer := range signers {
		if _, ok := seen[signer]; ok {
			continue
		}
		seen[signer] = struct{}{}
		weight += q.weights[signer]
	}
	return weight
}

// IsQuorum returns true if [signers] carry at least a quorum of the total weight.
func (q *QuorumChecker) IsQuorum(signers []NodeID) bool {
	if q.totalWeight == 0 {
		return false
	}
	return q.WeightOf(signers) >= Quorum(q.totalWeight)
}

// AboveByzantineThreshold returns true if [signers] carry more weight than the Byzantine nodes can,
// which means at least one of them is correct.
func (q *QuorumChecker) AboveByzantineThreshold(signers []NodeID) bool {
	if q.totalWeight == 0 {
		return false
	}
	return q.WeightOf(signers) > F(q.totalWeight)
}
