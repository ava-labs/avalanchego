// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"errors"
	"fmt"
	"math"

	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/utils/set"
)

// Op is an opcode
type Op byte

// Types of messages that may be sent between nodes
// Note: If you add a new parseable Op below, you must add it to either
// [UnrequestedOps] or [FailedToResponseOps].
//
// Each Op has the value of its [wire.MessageType], so unwrap can convert a
// message type to its Op.
const (
	// Handshake:
	PingOp        = Op(wire.MessageTypePing)
	PongOp        = Op(wire.MessageTypePong)
	HandshakeOp   = Op(wire.MessageTypeHandshake)
	GetPeerListOp = Op(wire.MessageTypeGetPeerList)
	PeerListOp    = Op(wire.MessageTypePeerList)
	// State sync:
	GetStateSummaryFrontierOp = Op(wire.MessageTypeGetStateSummaryFrontier)
	StateSummaryFrontierOp    = Op(wire.MessageTypeStateSummaryFrontier)
	GetAcceptedStateSummaryOp = Op(wire.MessageTypeGetAcceptedStateSummary)
	AcceptedStateSummaryOp    = Op(wire.MessageTypeAcceptedStateSummary)
	// Bootstrapping:
	GetAcceptedFrontierOp = Op(wire.MessageTypeGetAcceptedFrontier)
	AcceptedFrontierOp    = Op(wire.MessageTypeAcceptedFrontier)
	GetAcceptedOp         = Op(wire.MessageTypeGetAccepted)
	AcceptedOp            = Op(wire.MessageTypeAccepted)
	GetAncestorsOp        = Op(wire.MessageTypeGetAncestors)
	AncestorsOp           = Op(wire.MessageTypeAncestors)
	// Consensus:
	GetOp       = Op(wire.MessageTypeGet)
	PutOp       = Op(wire.MessageTypePut)
	PushQueryOp = Op(wire.MessageTypePushQuery)
	PullQueryOp = Op(wire.MessageTypePullQuery)
	ChitsOp     = Op(wire.MessageTypeChits)
	// Application:
	AppRequestOp  = Op(wire.MessageTypeAppRequest)
	AppErrorOp    = Op(wire.MessageTypeAppError)
	AppResponseOp = Op(wire.MessageTypeAppResponse)
	AppGossipOp   = Op(wire.MessageTypeAppGossip)
	// Simplex
	SimplexOp = Op(wire.MessageTypeSimplex)
)

// Types of internal messages that the node creates for itself, such as a
// timeout. They have no [wire.MessageType], so their values count down from
// the largest Op and do not overlap the message types. If a collision occurs,
// [Op.String] does not compile, because two of its cases will have the same value.
const (
	// State sync:
	GetStateSummaryFrontierFailedOp Op = math.MaxUint8 - iota
	GetAcceptedStateSummaryFailedOp
	// Bootstrapping:
	GetAcceptedFrontierFailedOp
	GetAcceptedFailedOp
	GetAncestorsFailedOp
	// Consensus:
	GetFailedOp
	QueryFailedOp
	// Internal:
	ConnectedOp
	DisconnectedOp
	NotifyOp
	GossipRequestOp
)

var (
	// UnrequestedOps are operations that are expected to be seen without having
	// requested them. For example, a peer may receive a Get request for a block
	// without having sent a message previously.
	UnrequestedOps = set.Of(
		GetAcceptedFrontierOp,
		GetAcceptedOp,
		GetAncestorsOp,
		GetOp,
		PushQueryOp,
		PullQueryOp,
		AppRequestOp,
		AppGossipOp,
		GetStateSummaryFrontierOp,
		GetAcceptedStateSummaryOp,
		SimplexOp,
	)
	// FailedToResponseOps maps response failure messages to their successful
	// counterparts.
	FailedToResponseOps = map[Op]Op{
		GetStateSummaryFrontierFailedOp: StateSummaryFrontierOp,
		GetAcceptedStateSummaryFailedOp: AcceptedStateSummaryOp,
		GetAcceptedFrontierFailedOp:     AcceptedFrontierOp,
		GetAcceptedFailedOp:             AcceptedOp,
		GetAncestorsFailedOp:            AncestorsOp,
		GetFailedOp:                     PutOp,
		QueryFailedOp:                   ChitsOp,
		AppErrorOp:                      AppResponseOp,
	}

	errUnknownMessageType = errors.New("unknown message type")
)

func (op Op) String() string {
	switch op {
	// Handshake
	case PingOp:
		return "ping"
	case PongOp:
		return "pong"
	case HandshakeOp:
		return "handshake"
	case GetPeerListOp:
		return "get_peerlist"
	case PeerListOp:
		return "peerlist"
	// State sync
	case GetStateSummaryFrontierOp:
		return "get_state_summary_frontier"
	case GetStateSummaryFrontierFailedOp:
		return "get_state_summary_frontier_failed"
	case StateSummaryFrontierOp:
		return "state_summary_frontier"
	case GetAcceptedStateSummaryOp:
		return "get_accepted_state_summary"
	case GetAcceptedStateSummaryFailedOp:
		return "get_accepted_state_summary_failed"
	case AcceptedStateSummaryOp:
		return "accepted_state_summary"
	// Bootstrapping
	case GetAcceptedFrontierOp:
		return "get_accepted_frontier"
	case GetAcceptedFrontierFailedOp:
		return "get_accepted_frontier_failed"
	case AcceptedFrontierOp:
		return "accepted_frontier"
	case GetAcceptedOp:
		return "get_accepted"
	case GetAcceptedFailedOp:
		return "get_accepted_failed"
	case AcceptedOp:
		return "accepted"
	case GetAncestorsOp:
		return "get_ancestors"
	case GetAncestorsFailedOp:
		return "get_ancestors_failed"
	case AncestorsOp:
		return "ancestors"
	// Consensus
	case GetOp:
		return "get"
	case GetFailedOp:
		return "get_failed"
	case PutOp:
		return "put"
	case PushQueryOp:
		return "push_query"
	case PullQueryOp:
		return "pull_query"
	case QueryFailedOp:
		return "query_failed"
	case ChitsOp:
		return "chits"
	// Application
	case AppRequestOp:
		return "app_request"
	case AppErrorOp:
		return "app_error"
	case AppResponseOp:
		return "app_response"
	case AppGossipOp:
		return "app_gossip"
	// Internal
	case ConnectedOp:
		return "connected"
	case DisconnectedOp:
		return "disconnected"
	case NotifyOp:
		return "notify"
	case GossipRequestOp:
		return "gossip_request"
	// Simplex
	case SimplexOp:
		return "simplex"
	default:
		return "unknown"
	}
}

func unwrap(m *wire.Message) (fmt.Stringer, Op, error) {
	// The exhaustive linter reports a [wire.MessageType] that has no case here.
	//exhaustive:enforce
	switch t := m.WhichCanotoMessage(); t {
	// Handshake:
	case wire.MessageTypePing:
		return m.Ping, Op(t), nil
	case wire.MessageTypePong:
		return m.Pong, Op(t), nil
	case wire.MessageTypeHandshake:
		return m.Handshake, Op(t), nil
	case wire.MessageTypeGetPeerList:
		return m.GetPeerList, Op(t), nil
	case wire.MessageTypePeerList:
		return m.PeerList, Op(t), nil
	// State sync:
	case wire.MessageTypeGetStateSummaryFrontier:
		return m.GetStateSummaryFrontier, Op(t), nil
	case wire.MessageTypeStateSummaryFrontier:
		return m.StateSummaryFrontier, Op(t), nil
	case wire.MessageTypeGetAcceptedStateSummary:
		return m.GetAcceptedStateSummary, Op(t), nil
	case wire.MessageTypeAcceptedStateSummary:
		return m.AcceptedStateSummary, Op(t), nil
	// Bootstrapping:
	case wire.MessageTypeGetAcceptedFrontier:
		return m.GetAcceptedFrontier, Op(t), nil
	case wire.MessageTypeAcceptedFrontier:
		return m.AcceptedFrontier, Op(t), nil
	case wire.MessageTypeGetAccepted:
		return m.GetAccepted, Op(t), nil
	case wire.MessageTypeAccepted:
		return m.Accepted, Op(t), nil
	case wire.MessageTypeGetAncestors:
		return m.GetAncestors, Op(t), nil
	case wire.MessageTypeAncestors:
		return m.Ancestors, Op(t), nil
	// Consensus:
	case wire.MessageTypeGet:
		return m.Get, Op(t), nil
	case wire.MessageTypePut:
		return m.Put, Op(t), nil
	case wire.MessageTypePushQuery:
		return m.PushQuery, Op(t), nil
	case wire.MessageTypePullQuery:
		return m.PullQuery, Op(t), nil
	case wire.MessageTypeChits:
		return m.Chits, Op(t), nil
	// Application:
	case wire.MessageTypeAppRequest:
		return m.AppRequest, Op(t), nil
	case wire.MessageTypeAppResponse:
		return m.AppResponse, Op(t), nil
	case wire.MessageTypeAppError:
		return m.AppError, Op(t), nil
	case wire.MessageTypeAppGossip:
		return m.AppGossip, Op(t), nil
	// Simplex
	case wire.MessageTypeSimplex:
		return m.Simplex, Op(t), nil
	case wire.MessageTypeUnset, wire.MessageTypeCompressedZstd:
		fallthrough
	default:
		return nil, 0, fmt.Errorf("%w: field %d", errUnknownMessageType, t)
	}
}
