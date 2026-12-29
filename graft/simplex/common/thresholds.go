// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package common

// IsQuorum returns true if the given signers constitute a quorum of the given validator set.
// Duplicate signers are counted once, and signers not in the validator set carry no weight.
func IsQuorum(signers NodeIDs, validators Nodes) bool {
	// TODO: This implementation currently can overflow, the overflow is fixed in https://github.com/ava-labs/avalanchego/pull/6511
	signers = signers.Deduplicate()
	return weightOfSigners(signers, validators) >= Quorum(validators.Weights().Sum())
}

// AboveByzantineThreshold returns true if the given signers constitute a set that includes
// at least one non Byzantine node of the given validator set.
// Duplicate signers are counted once, and signers not in the validator set carry no weight.
func AboveByzantineThreshold(signers NodeIDs, validators Nodes) bool {
	// TODO: This implementation currently can overflow, the overflow is fixed in https://github.com/ava-labs/avalanchego/pull/6511
	signers = signers.Deduplicate()
	return 3*weightOfSigners(signers, validators) > validators.Weights().Sum()
}

// weightOfSigners returns the total weight of the given signers in the given validator set.
// The signers must not contain duplicates.
func weightOfSigners(signers NodeIDs, validators Nodes) uint64 {
	weights := make(map[NodeID]uint64, len(validators))
	for _, node := range validators {
		weights[node.Id] = node.Weight
	}

	var weight uint64
	for _, signer := range signers {
		weight += weights[signer]
	}
	return weight
}
