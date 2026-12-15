// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package common

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
)

func quorumTestNodes(weights ...uint64) (Nodes, NodeIDs) {
	nodes := make(Nodes, len(weights))
	for i, weight := range weights {
		nodes[i] = Node{Id: NodeID{ShortID: ids.ShortID{byte(i + 1)}}, Weight: weight}
	}
	return nodes, nodes.NodeIDs()
}

func TestQuorumChecker(t *testing.T) {
	unknown := NodeID{ShortID: ids.ShortID{0xff}}

	tests := []struct {
		name                    string
		weights                 []uint64
		signers                 func(NodeIDs) []NodeID
		isQuorum                bool
		aboveByzantineThreshold bool
	}{
		{
			name:    "equal weights below quorum",
			weights: []uint64{1, 1, 1, 1},
			signers: func(n NodeIDs) []NodeID { return []NodeID{n[0], n[1]} },
			// f = 1, so two signers include a correct one.
			aboveByzantineThreshold: true,
		},
		{
			name:                    "equal weights exact quorum",
			weights:                 []uint64{1, 1, 1, 1},
			signers:                 func(n NodeIDs) []NodeID { return []NodeID{n[0], n[1], n[2]} },
			isQuorum:                true,
			aboveByzantineThreshold: true,
		},
		{
			name:    "equal weights at most f signers",
			weights: []uint64{1, 1, 1, 1},
			signers: func(n NodeIDs) []NodeID { return []NodeID{n[0]} },
		},
		{
			name:                    "unknown signer carries no weight",
			weights:                 []uint64{1, 1, 1, 1},
			signers:                 func(n NodeIDs) []NodeID { return []NodeID{n[0], n[1], unknown} },
			aboveByzantineThreshold: true,
		},
		{
			name:                    "duplicates are counted once and still meet quorum",
			weights:                 []uint64{1, 1, 1, 1},
			signers:                 func(n NodeIDs) []NodeID { return []NodeID{n[0], n[0], n[1], n[2]} },
			isQuorum:                true,
			aboveByzantineThreshold: true,
		},
		{
			name:                    "duplicates are counted once and do not meet quorum",
			weights:                 []uint64{1, 1, 1, 1},
			signers:                 func(n NodeIDs) []NodeID { return []NodeID{n[0], n[0], n[1]} },
			aboveByzantineThreshold: true,
		},
		{
			name:    "many low stake signers",
			weights: []uint64{100, 100, 100, 100, 1, 1, 1},
			signers: func(n NodeIDs) []NodeID { return []NodeID{n[4], n[5], n[6]} },
		},
		{
			name:                    "a single high stake signer is above the Byzantine threshold",
			weights:                 []uint64{200, 50, 50, 50},
			signers:                 func(n NodeIDs) []NodeID { return []NodeID{n[0]} },
			aboveByzantineThreshold: true,
		},
		{
			name:                    "stake weighted quorum",
			weights:                 []uint64{2, 2, 5, 1},
			signers:                 func(n NodeIDs) []NodeID { return []NodeID{n[0], n[2]} },
			isQuorum:                true,
			aboveByzantineThreshold: true,
		},
		{
			name:                    "stake weighted below quorum",
			weights:                 []uint64{2, 2, 5, 1},
			signers:                 func(n NodeIDs) []NodeID { return []NodeID{n[0], n[1], n[3]} },
			aboveByzantineThreshold: true,
		},
		{
			name:    "zero total weight",
			weights: []uint64{0, 0, 0, 0},
			signers: func(n NodeIDs) []NodeID { return n },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes, nodeIDs := quorumTestNodes(tt.weights...)
			q := NewQuorumChecker(nodes)
			signers := tt.signers(nodeIDs)
			require.Equal(t, tt.isQuorum, q.IsQuorum(signers))
			require.Equal(t, tt.aboveByzantineThreshold, q.AboveByzantineThreshold(signers))
		})
	}
}
