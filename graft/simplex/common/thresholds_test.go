// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package common

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
)

func TestIsQuorum(t *testing.T) {
	a := NodeID{ShortID: ids.ShortID{1}}
	b := NodeID{ShortID: ids.ShortID{2}}
	c := NodeID{ShortID: ids.ShortID{3}}
	d := NodeID{ShortID: ids.ShortID{4}}
	unknown := NodeID{ShortID: ids.ShortID{5}}

	// Total weight 4, quorum weight 3.
	equalWeights := Nodes{{Id: a, Weight: 1}, {Id: b, Weight: 1}, {Id: c, Weight: 1}, {Id: d, Weight: 1}}
	// Total weight 100, quorum weight 67.
	unequalWeights := Nodes{{Id: a, Weight: 10}, {Id: b, Weight: 20}, {Id: c, Weight: 30}, {Id: d, Weight: 40}}

	testCases := []struct {
		name       string
		signers    NodeIDs
		validators Nodes
		expected   bool
	}{
		{
			name:       "no signers",
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "below quorum",
			signers:    NodeIDs{a, b},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "exact quorum",
			signers:    NodeIDs{a, b, c},
			validators: equalWeights,
			expected:   true,
		},
		{
			name:       "all validators",
			signers:    NodeIDs{a, b, c, d},
			validators: equalWeights,
			expected:   true,
		},
		{
			name:       "signer order does not matter",
			signers:    NodeIDs{d, a, c},
			validators: equalWeights,
			expected:   true,
		},
		{
			name:       "duplicates are counted once",
			signers:    NodeIDs{a, a, b},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "duplicates still meet quorum",
			signers:    NodeIDs{a, a, b, c},
			validators: equalWeights,
			expected:   true,
		},
		{
			name:       "a single signer repeated a quorum of times",
			signers:    NodeIDs{a, a, a},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "a heavy signer repeated is counted once",
			signers:    NodeIDs{d, d},
			validators: unequalWeights,
			expected:   false,
		},
		{
			name:       "duplicates interleaved with distinct signers",
			signers:    NodeIDs{c, d, c, d},
			validators: unequalWeights,
			expected:   true,
		},
		{
			name:       "duplicates of an unknown signer carry no weight",
			signers:    NodeIDs{a, b, unknown, unknown},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "unknown signer carries no weight",
			signers:    NodeIDs{a, b, unknown},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "weighted below quorum",
			signers:    NodeIDs{a, b, c},
			validators: unequalWeights,
			expected:   false,
		},
		{
			name:       "weighted quorum with fewer signers",
			signers:    NodeIDs{c, d},
			validators: unequalWeights,
			expected:   true,
		},
		{
			name:       "weighted one below quorum weight",
			signers:    NodeIDs{b, d},
			validators: Nodes{{Id: a, Weight: 34}, {Id: b, Weight: 26}, {Id: c, Weight: 0}, {Id: d, Weight: 40}},
			expected:   false,
		},
		{
			name:       "weighted exact quorum weight",
			signers:    NodeIDs{b, d},
			validators: Nodes{{Id: a, Weight: 33}, {Id: b, Weight: 27}, {Id: c, Weight: 0}, {Id: d, Weight: 40}},
			expected:   true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, IsQuorum(tc.signers, tc.validators))
		})
	}
}

func TestAboveByzantineThreshold(t *testing.T) {
	a := NodeID{ShortID: ids.ShortID{1}}
	b := NodeID{ShortID: ids.ShortID{2}}
	c := NodeID{ShortID: ids.ShortID{3}}
	d := NodeID{ShortID: ids.ShortID{4}}
	unknown := NodeID{ShortID: ids.ShortID{5}}

	// Total weight 4, more than 2 is needed.
	equalWeights := Nodes{{Id: a, Weight: 1}, {Id: b, Weight: 1}, {Id: c, Weight: 1}, {Id: d, Weight: 1}}
	// Total weight 100, more than 50 is needed.
	unequalWeights := Nodes{{Id: a, Weight: 10}, {Id: b, Weight: 20}, {Id: c, Weight: 30}, {Id: d, Weight: 40}}

	testCases := []struct {
		name       string
		signers    NodeIDs
		validators Nodes
		expected   bool
	}{
		{
			name:       "no signers",
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "exactly half is not above threshold",
			signers:    NodeIDs{a, b},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "more than half",
			signers:    NodeIDs{a, b, c},
			validators: equalWeights,
			expected:   true,
		},
		{
			name:       "duplicates are counted once",
			signers:    NodeIDs{a, a, b, b},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "a single signer repeated more than half of the times",
			signers:    NodeIDs{a, a, a},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "a heavy signer repeated is counted once",
			signers:    NodeIDs{d, d},
			validators: unequalWeights,
			expected:   false,
		},
		{
			name:       "duplicates still above threshold",
			signers:    NodeIDs{b, d, b, d},
			validators: unequalWeights,
			expected:   true,
		},
		{
			name:       "unknown signer carries no weight",
			signers:    NodeIDs{a, b, unknown},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "weighted exactly half",
			signers:    NodeIDs{b, c},
			validators: unequalWeights,
			expected:   false,
		},
		{
			name:       "weighted above half",
			signers:    NodeIDs{b, d},
			validators: unequalWeights,
			expected:   true,
		},
		{
			name:       "single heavy signer above half",
			signers:    NodeIDs{d},
			validators: Nodes{{Id: a, Weight: 10}, {Id: b, Weight: 20}, {Id: c, Weight: 10}, {Id: d, Weight: 60}},
			expected:   true,
		},
		{
			name:       "weighted below half",
			signers:    NodeIDs{a, b},
			validators: unequalWeights,
			expected:   false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, AboveByzantineThreshold(tc.signers, tc.validators))
		})
	}
}
