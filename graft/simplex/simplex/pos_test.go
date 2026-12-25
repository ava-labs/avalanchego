// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex_test

import (
	"testing"
	"time"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/graft/simplex/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/testutil"
	. "github.com/ava-labs/avalanchego/graft/simplex/testutil/ids"
	"github.com/stretchr/testify/require"
)

func TestPoS(t *testing.T) {
	nodes := ShortIDs(4)

	// The total weight is 10, so a quorum needs a weight of 7.
	net := testutil.NewControlledNetworkWithWeights(t, common.Nodes{
		{Id: nodes[0], Weight: 2},
		{Id: nodes[1], Weight: 2},
		{Id: nodes[2], Weight: 5},
		{Id: nodes[3], Weight: 1},
	})
	testConf := &testutil.TestNodeConfig{ReplicationEnabled: true}
	testutil.NewControlledSimplexNode(t, nodes[0], net, testConf)
	testutil.NewControlledSimplexNode(t, nodes[1], net, testConf)
	testutil.NewControlledSimplexNode(t, nodes[2], net, testConf)
	testutil.NewControlledSimplexNode(t, nodes[3], net, testConf)

	net.StartInstances()
	defer net.StopInstances()

	// Totally order 4 blocks, each proposed by a different node

	for seq := uint64(0); seq < 5; seq++ {
		net.TriggerLeaderBlockBuilder(seq)
		for _, n := range net.Instances {
			n.Storage.WaitForBlockCommit(seq)
		}
	}

	for i := range net.Instances {
		require.Equal(t, uint64(5), net.Instances[i].E.Metadata().Round)
	}

	// Next, disconnect the second node which has 20% of the stake
	net.Disconnect(nodes[1])

	net.AdvanceWithoutLeader(5, nodes[1])

	// Re-connect it and ensure it catches up
	net.Connect(nodes[1])

	net.TriggerLeaderBlockBuilder(6)
	for i, n := range net.Instances {
		if i == 1 {
			continue
		}
		n.Storage.WaitForBlockCommit(5)
	}

	net.Instances[1].Storage.WaitForBlockCommit(5)

	net.TriggerLeaderBlockBuilder(7)
	for _, n := range net.Instances {
		n.Storage.WaitForBlockCommit(6)
	}

	net.TriggerLeaderBlockBuilder(8)
	for _, n := range net.Instances {
		n.Storage.WaitForBlockCommit(7)
	}

	// Ensure the leader is the second node
	require.Equal(t, nodes[1], simplex.LeaderForRound(nodes, 9))

	// Take down the first node and the last node, leave only the second and third node.
	net.Disconnect(nodes[0])
	net.Disconnect(nodes[3])

	// At this point the second node is blacklisted, so we skip this round.
	testutil.WaitToEnterRound(t, net.Instances[1].E, 10)
	testutil.WaitToEnterRound(t, net.Instances[2].E, 10)

	net.TriggerLeaderBlockBuilder(10)
	for _, n := range net.Instances {
		if n.E.ID == nodes[0] || n.E.ID == nodes[3] {
			continue
		}
		n.Storage.WaitForBlockCommit(8)
	}

	// Bring up the two nodes back.
	net.Connect(nodes[0])
	net.Connect(nodes[3])

	// Have the second and third nodes advance until the next block is committed.
	// Which rounds get skipped depends on which leaders are blacklisted by then, so we trigger
	// the block builder of every node, and only the leader of the current round builds a block.
	for net.Instances[1].Storage.NumBlocks() < 10 || net.Instances[2].Storage.NumBlocks() < 10 {
		for _, n := range net.Instances {
			n.TriggerNewBlock()
			if n.E.ID == nodes[0] || n.E.ID == nodes[3] {
				continue
			}
			n.BlockShouldBeBuilt()
			n.AdvanceTime(n.E.MaxProposalWait / 4)
		}

		time.Sleep(time.Millisecond * 100)
	}

	// Ensure all nodes including those that were offline, now caught up with the latest block.
	for _, n := range net.Instances {
		n.Storage.WaitForBlockCommit(9)
	}

	// Now, disconnect the node with the highest stake (node 3) and observe the network is stuck:
	// the rest of the nodes carry a weight of 5, while a quorum needs a weight of 7.
	net.Disconnect(nodes[2])

	// Wait for the rest of the nodes to time out on the round they are stuck in.
	// The third node may have voted before it was disconnected, so the rest of the nodes
	// may still complete the round they were in, but not the rounds that follow it.
	// The leader of the round may be blacklisted, in which case it neither proposes a block
	// nor votes to skip its own round, so we only wait for the other nodes to time out.
	stuckRounds := make(map[int]uint64)
	for len(stuckRounds) < 3 {
		for i, n := range net.Instances {
			if n.E.ID == nodes[2] {
				continue
			}
			n.TriggerNewBlock()
			n.BlockShouldBeBuilt()
			n.AdvanceTime(n.E.MaxProposalWait / 4)
			round := n.E.Metadata().Round
			if n.E.ID == simplex.LeaderForRound(nodes, round) || n.WAL.ContainsEmptyVote(round) {
				stuckRounds[i] = round
			}
		}
		time.Sleep(time.Millisecond * 100)
	}

	committedBlocks := make(map[int]uint64)
	for i, n := range net.Instances {
		committedBlocks[i] = n.Storage.NumBlocks()
	}

	// Keep advancing time, and ensure no node makes progress.
	for range 10 {
		for i, n := range net.Instances {
			if n.E.ID == nodes[2] {
				continue
			}
			n.AdvanceTime(n.E.MaxProposalWait / 4)
			require.Equal(t, stuckRounds[i], n.E.Metadata().Round)
			require.Equal(t, committedBlocks[i], n.Storage.NumBlocks())
		}
		time.Sleep(time.Millisecond * 100)
	}

	for i, n := range net.Instances {
		if n.E.ID == nodes[2] {
			continue
		}
		require.False(t, n.WAL.ContainsEmptyNotarization(stuckRounds[i]))
	}
}
