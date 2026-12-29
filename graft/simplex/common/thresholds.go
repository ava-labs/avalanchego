// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package common

import "golang.org/x/exp/constraints"

// Quorum returns the minimal weight Q such that any two sets of weight Q
// intersect in more than F, where F = ⌊(N-1)/3⌋ is the maximal Byzantine weight.
// That is, 2Q > N + F, so Q = ⌊(N + F) / 2⌋ + 1.
func Quorum[N constraints.Integer](n N) N {
	// N + F may overflow when N is close to the max value,
	// so N and F are halved separately: ⌊(N + F) / 2⌋ = ⌊N/2⌋ + ⌊F/2⌋ + carry,
	// where carry is 1 if both N and F are odd (two remainders of 1/2 add up to 1),
	// and 0 otherwise.
	f := (n - 1) / 3
	carry := n & f & 1
	return n/2 + f/2 + carry + 1
}

// IsQuorum returns true if the given signers constitute a quorum of the given validator set.
// Duplicate signers are counted once, and signers not in the validator set carry no weight.
func IsQuorum(signers NodeIDs, validators Nodes) bool {
	signers = signers.Deduplicate()
	return weightOfSigners(signers, validators) >= Quorum(validators.Weights().Sum())
}

// AboveByzantineThreshold returns true if the given signers constitute a set that includes
// at least one non Byzantine node of the given validator set.
// Duplicate signers are counted once, and signers not in the validator set carry no weight.
func AboveByzantineThreshold(signers NodeIDs, validators Nodes) bool {
	signers = signers.Deduplicate()
	// 3*weight may overflow, so compare against a third of the total weight instead.
	// Rounding down is safe: for integers, 3*weight > total if and only if weight > ⌊total/3⌋.
	return weightOfSigners(signers, validators) > validators.Weights().Sum()/3
}

// weightOfSigners returns the total weight of the given signers in the given validator set.
// The signers must not contain duplicates.
func weightOfSigners(signers NodeIDs, validators Nodes) uint64 {
	signerSet := make(map[NodeID]struct{})
	for _, id := range signers {
		signerSet[id] = struct{}{}
	}
	var weight uint64
	for _, validator := range validators {
		if _, has := signerSet[validator.Id]; has {
			weight += validator.Weight
		}
	}
	return weight
}
