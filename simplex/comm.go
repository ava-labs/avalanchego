// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"errors"
	"fmt"

	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/graft/simplex/wire"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/message"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/snow/networking/sender"
	"github.com/ava-labs/avalanchego/subnets"
	"github.com/ava-labs/avalanchego/utils/set"

	simplexcommon "github.com/ava-labs/avalanchego/graft/simplex/common"
)

var (
	_               simplexcommon.Communication = (*Comm)(nil)
	errNodeNotFound                             = errors.New("node not found in the validator list")
)

type Comm struct {
	logger   simplexcommon.Logger
	subnetID ids.ID
	chainID  ids.ID
	// broadcastNodes are the nodes that should receive broadcast messages
	broadcastNodes set.Set[ids.NodeID]
	// allNodes are the IDs of all the nodes in the subnet
	allNodes simplexcommon.Nodes

	// sender is used to send messages to other nodes
	sender     sender.ExternalSender
	msgBuilder message.OutboundMsgBuilder
}

func NewComm(config *Config) (*Comm, error) {
	broadcastNodes := set.NewSet[ids.NodeID](len(config.Params.InitialValidators) - 1)
	allNodes := make([]simplexcommon.Node, 0, len(config.Params.InitialValidators))

	includesOurNodeID := false
	// grab all the nodes that are validators for the subnet
	for _, vd := range config.Params.InitialValidators {
		node := simplexcommon.Node{
			Id:     simplexcommon.NodeIDFromAvalancheID(vd.NodeID),
			PK:     vd.PublicKey,
			Weight: uint64(1), // TODO: set equal weights for now
		}

		allNodes = append(allNodes, node)
		if vd.NodeID == config.Ctx.NodeID {
			includesOurNodeID = true
			continue // skip our own node ID
		}

		broadcastNodes.Add(vd.NodeID)
	}

	if !includesOurNodeID {
		config.Log.Warn("Our node is not a validator for the subnet",
			zap.Stringer("nodeID", config.Ctx.NodeID),
			zap.Stringer("chainID", config.Ctx.ChainID),
			zap.Stringer("subnetID", config.Ctx.SubnetID),
		)
		return nil, fmt.Errorf("our %w: %s", errNodeNotFound, config.Ctx.NodeID)
	}

	return &Comm{
		subnetID:       config.Ctx.SubnetID,
		broadcastNodes: broadcastNodes,
		allNodes:       allNodes,
		logger:         config.Log,
		sender:         config.Sender,
		msgBuilder:     config.OutboundMsgBuilder,
		chainID:        config.Ctx.ChainID,
	}, nil
}

func (c *Comm) Validators() simplexcommon.Nodes {
	return c.allNodes
}

func (c *Comm) Send(msg *simplexcommon.Message, destination simplexcommon.NodeID) {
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

	c.sender.Send(outboundMsg, common.SendConfig{NodeIDs: set.Of(dest)}, c.subnetID, subnets.NoOpAllower)
}

func (c *Comm) Broadcast(msg *simplexcommon.Message) {
	outboundMsg, err := c.simplexMessageToOutboundMessage(msg)
	if err != nil {
		c.logger.Error("Failed creating message", zap.Error(err))
		return
	}

	c.sender.Send(outboundMsg, common.SendConfig{NodeIDs: c.broadcastNodes}, c.subnetID, subnets.NoOpAllower)
}

func (c *Comm) simplexMessageToOutboundMessage(msg *simplexcommon.Message) (*message.OutboundMessage, error) {
	simplexMsg, err := simplexMessageToP2P(c.chainID, msg)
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
