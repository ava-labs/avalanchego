// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"errors"
	"fmt"
	"sync"

	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/wire"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/message"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/snow/networking/sender"
	"github.com/ava-labs/avalanchego/subnets"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/set"

	simplexcommon "github.com/ava-labs/avalanchego/graft/simplex/common"
)

var (
	_               simplex.Broadcaster = (*comm)(nil)
	_               simplex.Sender      = (*comm)(nil)
	errNodeNotFound                     = errors.New("node not found in the validator list")
)

type comm struct {
	logger simplexcommon.Logger
	ctx    SimplexChainContext

	// connectedNodes are the nodes that should receive broadcast messages(all nodes connected to us)
	connectedNodes set.Set[ids.NodeID]

	lock sync.Mutex

	// sender is used to send messages to other nodes
	sender     sender.ExternalSender
	msgBuilder message.OutboundMsgBuilder
}

func NewComm(log logging.Logger, simplexContext SimplexChainContext, sender sender.ExternalSender, msgBuilder message.OutboundMsgBuilder) *comm {
	return &comm{
		ctx:            simplexContext,
		connectedNodes: set.NewSet[ids.NodeID](0),
		logger:         log,
		sender:         sender,
		msgBuilder:     msgBuilder,
	}
}

func (c *comm) Send(msg *simplexcommon.Message, destination simplexcommon.NodeID) {
	outboundMsg, err := c.simplexMessageToOutboundMessage(msg)
	if err != nil {
		c.logger.Error("Failed creating message", zap.Error(err))
		return
	}

	if outboundMsg == nil {
		c.logger.Debug("Outbound message is nil")
		return
	}

	dest, err := destination.ToAvalancheID()
	if err != nil {
		c.logger.Error("Failed to convert destination NodeID", zap.Error(err))
		return
	}

	c.sender.Send(outboundMsg, common.SendConfig{NodeIDs: set.Of(dest)}, c.ctx.SubnetID, subnets.NoOpAllower)
}

func (c *comm) Broadcast(msg *simplexcommon.Message) {
	c.lock.Lock()
	nodes := c.connectedNodes.List()
	c.lock.Unlock()

	outboundMsg, err := c.simplexMessageToOutboundMessage(msg)
	if err != nil {
		c.logger.Error("Failed creating message", zap.Error(err))
		return
	}

	c.sender.Send(outboundMsg, common.SendConfig{NodeIDs: set.Of(nodes...)}, c.ctx.SubnetID, subnets.NoOpAllower)
}

func (c *comm) simplexMessageToOutboundMessage(msg *simplexcommon.Message) (*message.OutboundMessage, error) {
	simplexMsg, err := simplexMessageToP2P(c.ctx.ChainID, msg)
	if err != nil {
		return nil, err
	}

	return c.msgBuilder.SimplexMessage(simplexMsg)
}

func simplexMessageToP2P(chainID ids.ID, msg *simplexcommon.Message) (*wire.Simplex, error) {
	switch {
	case msg.VerifiedBlockMessage != nil:
		return newBlockProposal(chainID, msg.VerifiedBlockMessage)
	case msg.VoteMessage != nil:
		return newVote(chainID, msg.VoteMessage)
	case msg.EmptyVoteMessage != nil:
		return newEmptyVote(chainID, msg.EmptyVoteMessage)
	case msg.FinalizeVote != nil:
		return newFinalizeVote(chainID, msg.FinalizeVote)
	case msg.Notarization != nil:
		return newNotarization(chainID, msg.Notarization), nil
	case msg.EmptyNotarization != nil:
		return newEmptyNotarization(chainID, msg.EmptyNotarization), nil
	case msg.Finalization != nil:
		return newFinalization(chainID, msg.Finalization), nil
	case msg.ReplicationRequest != nil:
		return newReplicationRequest(chainID, msg.ReplicationRequest), nil
	case msg.VerifiedReplicationResponse != nil:
		return newReplicationResponse(chainID, msg.VerifiedReplicationResponse), nil
	case msg.BlockDigestRequest != nil:
		return newBlockDigestRequest(chainID, msg.BlockDigestRequest), nil
	case msg.AuxiliaryInfo != nil:
		return newAuxiliaryInfo(chainID, msg.AuxiliaryInfo), nil
	case msg.EpochTransitionApproval != nil:
		return newEpochTransitionApproval(chainID, msg.EpochTransitionApproval)
	default:
		return nil, fmt.Errorf("unknown message type: %+v", msg)
	}
}

func (c *comm) connected(nodeID ids.NodeID) {
	c.lock.Lock()
	defer c.lock.Unlock()

	if c.ctx.NodeID == nodeID {
		return
	}
	c.connectedNodes.Add(nodeID)
}

func (c *comm) disconnected(nodeID ids.NodeID) {
	c.lock.Lock()
	defer c.lock.Unlock()

	c.connectedNodes.Remove(nodeID)
}
