// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package common

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
)

func TestQuorum(t *testing.T) {
	for _, testCase := range []struct {
		name string
		n    uint64
		f    uint64
		q    uint64
	}{
		{
			n: 1, f: 0,
			q: 1,
		},
		{
			n: 2, f: 0,
			q: 2,
		},
		{
			n: 3, f: 0,
			q: 2,
		},
		{
			n: 4, f: 1,
			q: 3,
		},
		{
			n: 5, f: 1,
			q: 4,
		},
		{
			n: 6, f: 1,
			q: 4,
		},
		{
			n: 7, f: 2,
			q: 5,
		},
		{
			n: 8, f: 2,
			q: 6,
		},
		{
			n: 9, f: 2,
			q: 6,
		},
		{
			n: 10, f: 3,
			q: 7,
		},
		{
			n: 11, f: 3,
			q: 8,
		},
		{
			n: 12, f: 3,
			q: 8,
		},
		{
			name: "largest n where n+f fits",
			n:    math.MaxUint64 - math.MaxUint64/4, f: math.MaxUint64 / 4,
			q: math.MaxUint64/2 + 1,
		},
		{
			name: "smallest n where n+f overflows",
			n:    math.MaxUint64 - math.MaxUint64/4 + 1, f: math.MaxUint64/4 + 1,
			q: math.MaxUint64/2 + 2,
		},
		{
			name: "n and f both odd",
			n:    math.MaxUint64 - 4, f: math.MaxUint64/3 - 2,
			q: 2*(math.MaxUint64/3) - 2,
		},
		{
			name: "max uint64",
			n:    math.MaxUint64, f: math.MaxUint64/3 - 1,
			q: 2 * (math.MaxUint64 / 3),
		},
	} {
		name := testCase.name
		if name == "" {
			name = fmt.Sprintf("%d", testCase.n)
		}
		t.Run(name, func(t *testing.T) {
			require.Equal(t, testCase.q, Quorum(testCase.n))
		})
	}
}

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

	// Total weight 4, more than 4/3 is needed, so at least 2.
	equalWeights := Nodes{{Id: a, Weight: 1}, {Id: b, Weight: 1}, {Id: c, Weight: 1}, {Id: d, Weight: 1}}
	// Total weight 100, more than 100/3 is needed, so at least 34.
	unequalWeights := Nodes{{Id: a, Weight: 10}, {Id: b, Weight: 20}, {Id: c, Weight: 30}, {Id: d, Weight: 40}}
	// Total weight 60, more than 20 is needed.
	divisibleByThree := Nodes{{Id: a, Weight: 10}, {Id: b, Weight: 20}, {Id: c, Weight: 30}}
	// Total weight is close to MaxUint64, so multiplying the weight of the signers may overflow.
	largeWeights := Nodes{{Id: a, Weight: math.MaxUint64 / 4}, {Id: b, Weight: math.MaxUint64 / 4}, {Id: c, Weight: math.MaxUint64 / 4}, {Id: d, Weight: math.MaxUint64 / 4}}
	// Total weight is exactly MaxUint64, which is divisible by three.
	maxWeight := Nodes{{Id: a, Weight: math.MaxUint64 / 3}, {Id: b, Weight: math.MaxUint64/3 - 1}, {Id: c, Weight: math.MaxUint64/3 + 1}}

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
			name:       "a single signer is not above threshold",
			signers:    NodeIDs{a},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "more than a third",
			signers:    NodeIDs{a, b},
			validators: equalWeights,
			expected:   true,
		},
		{
			name:       "duplicates are counted once",
			signers:    NodeIDs{a, a},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "a single signer repeated more than a third of the times",
			signers:    NodeIDs{a, a, a, a},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "a heavy signer repeated is counted once",
			signers:    NodeIDs{c, c},
			validators: unequalWeights,
			expected:   false,
		},
		{
			name:       "duplicates still above threshold",
			signers:    NodeIDs{a, c, a, c},
			validators: unequalWeights,
			expected:   true,
		},
		{
			name:       "unknown signer carries no weight",
			signers:    NodeIDs{a, unknown},
			validators: equalWeights,
			expected:   false,
		},
		{
			name:       "weighted exactly a third",
			signers:    NodeIDs{b},
			validators: divisibleByThree,
			expected:   false,
		},
		{
			name:       "weighted above a third",
			signers:    NodeIDs{a, b},
			validators: divisibleByThree,
			expected:   true,
		},
		{
			name:       "single heavy signer above a third",
			signers:    NodeIDs{d},
			validators: unequalWeights,
			expected:   true,
		},
		{
			name:       "weighted below a third",
			signers:    NodeIDs{a, b},
			validators: unequalWeights,
			expected:   false,
		},
		{
			name:       "large weights do not overflow",
			signers:    NodeIDs{a, b},
			validators: largeWeights,
			expected:   true,
		},
		{
			name:       "large weights below a third",
			signers:    NodeIDs{a},
			validators: largeWeights,
			expected:   false,
		},
		{
			name:       "max total weight exactly a third",
			signers:    NodeIDs{a},
			validators: maxWeight,
			expected:   false,
		},
		{
			name:       "max total weight just above a third",
			signers:    NodeIDs{c},
			validators: maxWeight,
			expected:   true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, AboveByzantineThreshold(tc.signers, tc.validators))
		})
	}
}
