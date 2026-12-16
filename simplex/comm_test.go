// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex/testutil"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/message"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/snow/networking/sender/sendertest"
	"github.com/ava-labs/avalanchego/subnets"
	"github.com/ava-labs/avalanchego/utils/set"

	simplexcommon "github.com/ava-labs/avalanchego/graft/simplex/common"
)

var testSimplexMessage = simplexcommon.Message{
	VoteMessage: &simplexcommon.Vote{
		Vote: simplexcommon.ToBeSignedVote{
			BlockHeader: simplexcommon.BlockHeader{
				ProtocolMetadata: simplexcommon.ProtocolMetadata{
					Version: 1,
					Epoch:   1,
					Round:   1,
					Seq:     1,
				},
			},
		},
		Signature: simplexcommon.Signature{
			Signer: simplexcommon.NodeIDFromAvalancheID(ids.GenerateTestNodeID()),
			Value:  []byte("dummy_signature"),
		},
	},
}

func TestCommSendMessage(t *testing.T) {
	config := newEngineConfig(t, 1)

	destinationNodeID := ids.GenerateTestNodeID()

	comm := NewComm(config.Log, config.Ctx, config.Sender, config.OutboundMsgBuilder)

	vote, err := newVote(config.Ctx.ChainID, testSimplexMessage.VoteMessage)
	require.NoError(t, err)
	outboundMsg, err := config.OutboundMsgBuilder.SimplexMessage(vote)
	require.NoError(t, err)
	expectedSendConfig := common.SendConfig{
		NodeIDs: set.Of(destinationNodeID),
	}
	sender := config.Sender.(*sendertest.External)
	sender.SendF = func(msg *message.OutboundMessage, c common.SendConfig, subnetID ids.ID, allower subnets.Allower) set.Set[ids.NodeID] {
		require.Equal(t, outboundMsg, msg)
		require.Equal(t, expectedSendConfig, c)
		require.Equal(t, config.Ctx.SubnetID, subnetID)
		require.Equal(t, subnets.NoOpAllower, allower)
		return nil
	}

	comm.Send(&testSimplexMessage, simplexcommon.NodeIDFromAvalancheID(destinationNodeID))
}

// TestCommBroadcast tests the Broadcast method sends to all nodes in the subnet
// not including the sending node.
func TestCommBroadcast(t *testing.T) {
	config := newEngineConfig(t, 3)
	ourNodeID := simplexcommon.NodeIDFromAvalancheID(config.Ctx.NodeID)
	comm := NewComm(config.Log, config.Ctx, config.Sender, config.OutboundMsgBuilder)
	vote, err := newVote(config.Ctx.ChainID, testSimplexMessage.VoteMessage)
	require.NoError(t, err)
	outboundMsg, err := config.OutboundMsgBuilder.SimplexMessage(vote)
	require.NoError(t, err)

	validators := config.Params.InitialValidators
	expectedNodes := make([]ids.NodeID, 0, len(validators)-1)
	for _, vldr := range validators {
		avaID := vldr.NodeID
		require.NoError(t, err)
		comm.connected(avaID)
		id, err := ourNodeID.ToAvalancheID()
		require.NoError(t, err)
		if vldr.NodeID.Compare(id) == 0 {
			continue // we do not expect to send ourselves the message
		}

		expectedNodes = append(expectedNodes, avaID)
	}

	expectedSendConfig := common.SendConfig{
		NodeIDs: set.Of(expectedNodes...),
	}

	sender := config.Sender.(*sendertest.External)
	sender.SendF = func(msg *message.OutboundMessage, c common.SendConfig, subnetID ids.ID, allower subnets.Allower) set.Set[ids.NodeID] {
		require.Equal(t, outboundMsg, msg)
		require.Equal(t, expectedSendConfig, c)
		require.Equal(t, config.Ctx.SubnetID, subnetID)
		require.Equal(t, subnets.NoOpAllower, allower)
		return nil
	}
	comm.Broadcast(&testSimplexMessage)

	// Disconnect peers one at a time. After each disconnect, Broadcast
	// should send only to the peers that are still connected.
	for i, node := range expectedNodes[:len(expectedNodes)-1] {
		comm.disconnected(node)
		expectedSendConfig = common.SendConfig{
			NodeIDs: set.Of(expectedNodes[i+1:]...),
		}
		comm.Broadcast(&testSimplexMessage)
	}
}

// TestCommBroadcastConcurrentPeerChanges tests that Broadcast can be called
// while peers are concurrently connecting and disconnecting.
func TestCommBroadcastConcurrentPeerChanges(t *testing.T) {
	config := newEngineConfig(t, 3)
	comm := NewComm(config.Log, config.Ctx, config.Sender, config.OutboundMsgBuilder)
	vote, err := newVote(config.Ctx.ChainID, testSimplexMessage.VoteMessage)
	require.NoError(t, err)
	outboundMsg, err := config.OutboundMsgBuilder.SimplexMessage(vote)
	require.NoError(t, err)

	validators := config.Params.InitialValidators
	expectedNodes := make([]ids.NodeID, 0, len(validators)-1)
	for _, vldr := range validators {
		comm.connected(vldr.NodeID)
		if vldr.NodeID == config.Ctx.NodeID {
			continue // we do not expect to send ourselves the message
		}

		expectedNodes = append(expectedNodes, vldr.NodeID)
	}

	// Every broadcast misses at most one disconnected peer node.
	allNodes := set.Of(expectedNodes...)
	sender := config.Sender.(*sendertest.External)
	sender.SendF = func(msg *message.OutboundMessage, c common.SendConfig, subnetID ids.ID, allower subnets.Allower) set.Set[ids.NodeID] {
		require.Equal(t, outboundMsg, msg)
		require.Subset(t, allNodes.List(), c.NodeIDs.List())
		require.GreaterOrEqual(t, c.NodeIDs.Len(), allNodes.Len()-1)
		require.Equal(t, config.Ctx.SubnetID, subnetID)
		require.Equal(t, subnets.NoOpAllower, allower)
		return nil
	}

	var finished atomic.Bool

	// Go routine that connects and disconnects
	go func() {
		defer finished.Store(true)

		disconnectingTimes := 100
		for i := range disconnectingTimes {
			node := expectedNodes[i%len(expectedNodes)]
			comm.disconnected(node)
			time.Sleep(time.Millisecond)
			comm.connected(node)
		}
	}()

	for !finished.Load() {
		comm.Broadcast(&testSimplexMessage)
		time.Sleep(time.Millisecond)
	}
}

func TestSimplexMessageReplicationResponse(t *testing.T) {
	chainID := ids.GenerateTestID()
	tests := []struct {
		name string
		resp *simplexcommon.VerifiedReplicationResponse
	}{
		{
			name: "nil latest round",
			resp: &simplexcommon.VerifiedReplicationResponse{
				Data: []simplexcommon.VerifiedQuorumRound{
					{
						VerifiedBlock: testutil.NewTestBlock(simplexcommon.ProtocolMetadata{}, simplexcommon.Blacklist{}),
					},
				},
				LatestRound: nil,
			},
		},
		{
			name: "empty seqs",
			resp: &simplexcommon.VerifiedReplicationResponse{
				Data:        []simplexcommon.VerifiedQuorumRound{},
				LatestRound: nil,
			},
		},
		{
			name: "non-nil latest round",
			resp: &simplexcommon.VerifiedReplicationResponse{
				Data: []simplexcommon.VerifiedQuorumRound{},
				LatestRound: &simplexcommon.VerifiedQuorumRound{
					VerifiedBlock: testutil.NewTestBlock(simplexcommon.ProtocolMetadata{}, simplexcommon.Blacklist{}),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NotNil(t, newReplicationResponse(chainID, tt.resp))
		})
	}
}

// TestSimplexMessageRejectsLongSigner tests that a signature whose signer has a LongID
// is not sent with a truncated signer.
func TestSimplexMessageRejectsLongSigner(t *testing.T) {
	config := newEngineConfig(t, 1)
	comm := NewComm(config.Log, config.Ctx, config.Sender, config.OutboundMsgBuilder)

	vote := *testSimplexMessage.VoteMessage
	vote.Signature.Signer.LongID = [32]byte{1}

	_, err := comm.simplexMessageToOutboundMessage(&simplexcommon.Message{VoteMessage: &vote})
	require.ErrorIs(t, err, errInvalidSigner)
}
