// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"time"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/utils/timer/mockable"

	simplexwire "github.com/ava-labs/avalanchego/graft/simplex/wire"
)

var _ InboundMsgBuilder = (*inMsgBuilder)(nil)

type InboundMsgBuilder interface {
	// Parse reads given bytes as InboundMessage
	Parse(
		bytes []byte,
		nodeID ids.NodeID,
		onFinishedHandling func(),
	) (*InboundMessage, error)
}

type inMsgBuilder struct {
	builder *msgBuilder
}

func newInboundBuilder(builder *msgBuilder) InboundMsgBuilder {
	return &inMsgBuilder{
		builder: builder,
	}
}

func (b *inMsgBuilder) Parse(bytes []byte, nodeID ids.NodeID, onFinishedHandling func()) (*InboundMessage, error) {
	return b.builder.parseInbound(bytes, nodeID, onFinishedHandling)
}

func InboundGetStateSummaryFrontier(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     GetStateSummaryFrontierOp,
		Message: &wire.GetStateSummaryFrontier{
			ChainID:   chainID[:],
			RequestID: requestID,
			Deadline:  uint64(deadline),
		},
		Expiration: time.Now().Add(deadline),
	}
}

func InboundStateSummaryFrontier(
	chainID ids.ID,
	requestID uint32,
	summary []byte,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     StateSummaryFrontierOp,
		Message: &wire.StateSummaryFrontier{
			ChainID:   chainID[:],
			RequestID: requestID,
			Summary:   summary,
		},
		Expiration: mockable.MaxTime,
	}
}

func InboundGetAcceptedStateSummary(
	chainID ids.ID,
	requestID uint32,
	heights []uint64,
	deadline time.Duration,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     GetAcceptedStateSummaryOp,
		Message: &wire.GetAcceptedStateSummary{
			ChainID:   chainID[:],
			RequestID: requestID,
			Deadline:  uint64(deadline),
			Heights:   heights,
		},
		Expiration: time.Now().Add(deadline),
	}
}

func InboundAcceptedStateSummary(
	chainID ids.ID,
	requestID uint32,
	summaryIDs []ids.ID,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     AcceptedStateSummaryOp,
		Message: &wire.AcceptedStateSummary{
			ChainID:    chainID[:],
			RequestID:  requestID,
			SummaryIDs: summaryIDs,
		},
		Expiration: mockable.MaxTime,
	}
}

func InboundGetAcceptedFrontier(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     GetAcceptedFrontierOp,
		Message: &wire.GetAcceptedFrontier{
			ChainID:   chainID[:],
			RequestID: requestID,
			Deadline:  uint64(deadline),
		},
		Expiration: time.Now().Add(deadline),
	}
}

func InboundAcceptedFrontier(
	chainID ids.ID,
	requestID uint32,
	containerID ids.ID,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     AcceptedFrontierOp,
		Message: &wire.AcceptedFrontier{
			ChainID:     chainID[:],
			RequestID:   requestID,
			ContainerID: containerID,
		},
		Expiration: mockable.MaxTime,
	}
}

func InboundGetAccepted(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	containerIDs []ids.ID,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     GetAcceptedOp,
		Message: &wire.GetAccepted{
			ChainID:      chainID[:],
			RequestID:    requestID,
			Deadline:     uint64(deadline),
			ContainerIDs: containerIDs,
		},
		Expiration: time.Now().Add(deadline),
	}
}

func InboundAccepted(
	chainID ids.ID,
	requestID uint32,
	containerIDs []ids.ID,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     AcceptedOp,
		Message: &wire.Accepted{
			ChainID:      chainID[:],
			RequestID:    requestID,
			ContainerIDs: containerIDs,
		},
		Expiration: mockable.MaxTime,
	}
}

func InboundPushQuery(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	container []byte,
	requestedHeight uint64,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     PushQueryOp,
		Message: &wire.PushQuery{
			ChainID:         chainID[:],
			RequestID:       requestID,
			Deadline:        uint64(deadline),
			Container:       container,
			RequestedHeight: requestedHeight,
		},
		Expiration: time.Now().Add(deadline),
	}
}

func InboundPullQuery(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	containerID ids.ID,
	requestedHeight uint64,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     PullQueryOp,
		Message: &wire.PullQuery{
			ChainID:         chainID[:],
			RequestID:       requestID,
			Deadline:        uint64(deadline),
			ContainerID:     containerID,
			RequestedHeight: requestedHeight,
		},
		Expiration: time.Now().Add(deadline),
	}
}

func InboundChits(
	chainID ids.ID,
	requestID uint32,
	preferredID ids.ID,
	preferredIDAtHeight ids.ID,
	acceptedID ids.ID,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     ChitsOp,
		Message: &wire.Chits{
			ChainID:             chainID[:],
			RequestID:           requestID,
			PreferredID:         preferredID,
			PreferredIDAtHeight: preferredIDAtHeight,
			AcceptedID:          acceptedID,
		},
		Expiration: mockable.MaxTime,
	}
}

func InboundAppRequest(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	msg []byte,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     AppRequestOp,
		Message: &wire.AppRequest{
			ChainID:   chainID[:],
			RequestID: requestID,
			Deadline:  uint64(deadline),
			AppBytes:  msg,
		},
		Expiration: time.Now().Add(deadline),
	}
}

func InboundAppError(
	nodeID ids.NodeID,
	chainID ids.ID,
	requestID uint32,
	errorCode int32,
	errorMessage string,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     AppErrorOp,
		Message: &wire.AppError{
			ChainID:      chainID[:],
			RequestID:    requestID,
			ErrorCode:    errorCode,
			ErrorMessage: errorMessage,
		},
		Expiration: mockable.MaxTime,
	}
}

func InboundAppResponse(
	chainID ids.ID,
	requestID uint32,
	msg []byte,
	nodeID ids.NodeID,
) *InboundMessage {
	return &InboundMessage{
		NodeID: nodeID,
		Op:     AppResponseOp,
		Message: &wire.AppResponse{
			ChainID:   chainID[:],
			RequestID: requestID,
			AppBytes:  msg,
		},
		Expiration: mockable.MaxTime,
	}
}

// InboundSimplexMessage creates a new InboundMessage for simplex messages.
func InboundSimplexMessage(
	nodeID ids.NodeID,
	msg *simplexwire.Simplex,
) *InboundMessage {
	return &InboundMessage{
		NodeID:     nodeID,
		Op:         SimplexOp,
		Message:    msg,
		Expiration: mockable.MaxTime,
	}
}
