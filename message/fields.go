// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"errors"
	"time"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/utils/constants"

	simplexwire "github.com/ava-labs/avalanchego/graft/simplex/wire"
)

var (
	errMissingField = errors.New("message missing field")

	_ chainIDGetter = (*wire.GetStateSummaryFrontier)(nil)
	_ chainIDGetter = (*wire.StateSummaryFrontier)(nil)
	_ chainIDGetter = (*wire.GetAcceptedStateSummary)(nil)
	_ chainIDGetter = (*wire.AcceptedStateSummary)(nil)
	_ chainIDGetter = (*wire.GetAcceptedFrontier)(nil)
	_ chainIDGetter = (*wire.AcceptedFrontier)(nil)
	_ chainIDGetter = (*wire.GetAccepted)(nil)
	_ chainIDGetter = (*wire.Accepted)(nil)
	_ chainIDGetter = (*wire.GetAncestors)(nil)
	_ chainIDGetter = (*wire.Ancestors)(nil)
	_ chainIDGetter = (*wire.Get)(nil)
	_ chainIDGetter = (*wire.Put)(nil)
	_ chainIDGetter = (*wire.PushQuery)(nil)
	_ chainIDGetter = (*wire.PullQuery)(nil)
	_ chainIDGetter = (*wire.Chits)(nil)
	_ chainIDGetter = (*wire.AppRequest)(nil)
	_ chainIDGetter = (*wire.AppResponse)(nil)
	_ chainIDGetter = (*wire.AppGossip)(nil)
	_ chainIDGetter = (*simplexwire.Simplex)(nil)

	_ requestIDGetter = (*wire.GetStateSummaryFrontier)(nil)
	_ requestIDGetter = (*wire.StateSummaryFrontier)(nil)
	_ requestIDGetter = (*wire.GetAcceptedStateSummary)(nil)
	_ requestIDGetter = (*wire.AcceptedStateSummary)(nil)
	_ requestIDGetter = (*wire.GetAcceptedFrontier)(nil)
	_ requestIDGetter = (*wire.AcceptedFrontier)(nil)
	_ requestIDGetter = (*wire.GetAccepted)(nil)
	_ requestIDGetter = (*wire.Accepted)(nil)
	_ requestIDGetter = (*wire.GetAncestors)(nil)
	_ requestIDGetter = (*wire.Ancestors)(nil)
	_ requestIDGetter = (*wire.Get)(nil)
	_ requestIDGetter = (*wire.Put)(nil)
	_ requestIDGetter = (*wire.PushQuery)(nil)
	_ requestIDGetter = (*wire.PullQuery)(nil)
	_ requestIDGetter = (*wire.Chits)(nil)
	_ requestIDGetter = (*wire.AppRequest)(nil)
	_ requestIDGetter = (*wire.AppResponse)(nil)

	_ engineTypeGetter = (*wire.GetAncestors)(nil)

	_ deadlineGetter = (*wire.GetStateSummaryFrontier)(nil)
	_ deadlineGetter = (*wire.GetAcceptedStateSummary)(nil)
	_ deadlineGetter = (*wire.GetAcceptedFrontier)(nil)
	_ deadlineGetter = (*wire.GetAccepted)(nil)
	_ deadlineGetter = (*wire.GetAncestors)(nil)
	_ deadlineGetter = (*wire.Get)(nil)
	_ deadlineGetter = (*wire.PushQuery)(nil)
	_ deadlineGetter = (*wire.PullQuery)(nil)
	_ deadlineGetter = (*wire.AppRequest)(nil)
)

type chainIDGetter interface {
	GetChainID() []byte
}

func GetChainID(m any) (ids.ID, error) {
	msg, ok := m.(chainIDGetter)
	if !ok {
		return ids.Empty, errMissingField
	}
	chainIDBytes := msg.GetChainID()
	// TODO: Change the canoto messages to encode chainIDs as [ids.ID] directly,
	// rather than as []byte.
	//
	// The update path is:
	// 1. Prior to Igloo, add support for converting the zero value of the
	//    chainID to the P-chain ID.
	//
	// We are currently at this point in the update path.
	//
	// 2. After the Igloo upgrade and before the J-Upgrade, send the zero value
	//    of the chainID to indicate the P-chain ID, but still allow sending 32
	//    zeros for compatibility.
	// 3. After the J-Upgrade, change the canoto messages to use [ids.ID]
	//    directly, which will disallow sending 32 zeros rather than omitting
	//    the chainID for the P-chain.
	if len(chainIDBytes) == 0 {
		return constants.PlatformChainID, nil
	}
	return ids.ToID(chainIDBytes)
}

type requestIDGetter interface {
	GetRequestID() uint32
}

func GetRequestID(m any) (uint32, bool) {
	if msg, ok := m.(requestIDGetter); ok {
		return msg.GetRequestID(), true
	}
	return 0, false
}

type engineTypeGetter interface {
	GetEngineType() wire.EngineType
}

func GetEngineType(m any) (wire.EngineType, bool) {
	msg, ok := m.(engineTypeGetter)
	if !ok {
		return wire.EngineTypeUnspecified, false
	}
	return msg.GetEngineType(), true
}

type deadlineGetter interface {
	GetDeadline() uint64
}

func GetDeadline(m any) (time.Duration, bool) {
	msg, ok := m.(deadlineGetter)
	if !ok {
		return 0, false
	}
	deadline := msg.GetDeadline()
	return time.Duration(deadline), true
}
