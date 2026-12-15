// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"fmt"
	"net/netip"
	"time"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/utils/compression"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/ips"

	simplexwire "github.com/ava-labs/avalanchego/graft/simplex/wire"
)

var _ OutboundMsgBuilder = (*outMsgBuilder)(nil)

// OutboundMsgBuilder builds outbound messages. Outbound messages are returned
// with a reference count of 1. Once the reference count hits 0, the message
// bytes should no longer be accessed.
type OutboundMsgBuilder interface {
	Handshake(
		networkID uint32,
		myTime uint64,
		ip netip.AddrPort,
		client string,
		major uint32,
		minor uint32,
		patch uint32,
		upgradeTime uint64,
		ipSigningTime uint64,
		ipNodeIDSig []byte,
		ipBLSSig []byte,
		trackedSubnets []ids.ID,
		supportedACPs []uint32,
		objectedACPs []uint32,
		knownPeersFilter []byte,
		knownPeersSalt []byte,
		requestAllSubnetIPs bool,
	) (*OutboundMessage, error)

	GetPeerList(
		knownPeersFilter []byte,
		knownPeersSalt []byte,
		requestAllSubnetIPs bool,
	) (*OutboundMessage, error)

	PeerList(
		peers []*ips.ClaimedIPPort,
		bypassThrottling bool,
	) (*OutboundMessage, error)

	Ping(
		primaryUptime uint32,
	) (*OutboundMessage, error)

	Pong() (*OutboundMessage, error)

	GetStateSummaryFrontier(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
	) (*OutboundMessage, error)

	StateSummaryFrontier(
		chainID ids.ID,
		requestID uint32,
		summary []byte,
	) (*OutboundMessage, error)

	GetAcceptedStateSummary(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
		heights []uint64,
	) (*OutboundMessage, error)

	AcceptedStateSummary(
		chainID ids.ID,
		requestID uint32,
		summaryIDs []ids.ID,
	) (*OutboundMessage, error)

	GetAcceptedFrontier(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
	) (*OutboundMessage, error)

	AcceptedFrontier(
		chainID ids.ID,
		requestID uint32,
		containerID ids.ID,
	) (*OutboundMessage, error)

	GetAccepted(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
		containerIDs []ids.ID,
	) (*OutboundMessage, error)

	Accepted(
		chainID ids.ID,
		requestID uint32,
		containerIDs []ids.ID,
	) (*OutboundMessage, error)

	GetAncestors(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
		containerID ids.ID,
		engineType wire.EngineType,
	) (*OutboundMessage, error)

	Ancestors(
		chainID ids.ID,
		requestID uint32,
		containers [][]byte,
	) (*OutboundMessage, error)

	Get(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
		containerID ids.ID,
	) (*OutboundMessage, error)

	Put(
		chainID ids.ID,
		requestID uint32,
		container []byte,
	) (*OutboundMessage, error)

	PushQuery(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
		container []byte,
		requestedHeight uint64,
	) (*OutboundMessage, error)

	PullQuery(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
		containerID ids.ID,
		requestedHeight uint64,
	) (*OutboundMessage, error)

	Chits(
		chainID ids.ID,
		requestID uint32,
		preferredID ids.ID,
		preferredIDAtHeight ids.ID,
		acceptedID ids.ID,
		acceptedHeight uint64,
	) (*OutboundMessage, error)

	AppRequest(
		chainID ids.ID,
		requestID uint32,
		deadline time.Duration,
		msg []byte,
	) (*OutboundMessage, error)

	AppResponse(
		chainID ids.ID,
		requestID uint32,
		msg []byte,
	) (*OutboundMessage, error)

	AppError(
		chainID ids.ID,
		requestID uint32,
		errorCode int32,
		errorMessage string,
	) (*OutboundMessage, error)

	AppGossip(
		chainID ids.ID,
		msg []byte,
	) (*OutboundMessage, error)

	SimplexMessage(
		msg *simplexwire.Simplex,
	) (*OutboundMessage, error)
}

type outMsgBuilder struct {
	compressionType compression.Type

	builder *msgBuilder
}

// Use "message.NewCreator" to import this function
// since we do not expose "msgBuilder" yet
func newOutboundBuilder(compressionType compression.Type, builder *msgBuilder) OutboundMsgBuilder {
	return &outMsgBuilder{
		compressionType: compressionType,
		builder:         builder,
	}
}

func (b *outMsgBuilder) Ping(
	primaryUptime uint32,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			Ping: &wire.Ping{
				Uptime: primaryUptime,
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) Pong() (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			Pong: &wire.Pong{},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) Handshake(
	networkID uint32,
	myTime uint64,
	ip netip.AddrPort,
	client string,
	major uint32,
	minor uint32,
	patch uint32,
	upgradeTime uint64,
	ipSigningTime uint64,
	ipNodeIDSig []byte,
	ipBLSSig []byte,
	trackedSubnets []ids.ID,
	supportedACPs []uint32,
	objectedACPs []uint32,
	knownPeersFilter []byte,
	knownPeersSalt []byte,
	requestAllSubnetIPs bool,
) (*OutboundMessage, error) {
	if len(ipBLSSig) != bls.SignatureLen {
		return nil, fmt.Errorf("%w: BLS signature is %d bytes, not %d", errInvalidMessage, len(ipBLSSig), bls.SignatureLen)
	}

	knownPeers, err := bloomFilter(knownPeersFilter, knownPeersSalt)
	if err != nil {
		return nil, err
	}

	return b.builder.createOutbound(
		&wire.Message{
			Handshake: &wire.Handshake{
				NetworkID:      networkID,
				MyTime:         myTime,
				IPAddr:         ip.Addr().AsSlice(),
				IPPort:         uint32(ip.Port()),
				UpgradeTime:    upgradeTime,
				IPSigningTime:  ipSigningTime,
				IPNodeIDSig:    ipNodeIDSig,
				TrackedSubnets: trackedSubnets,
				Client: wire.Client{
					Name:  client,
					Major: major,
					Minor: minor,
					Patch: patch,
				},
				SupportedACPs: supportedACPs,
				ObjectedACPs:  objectedACPs,
				KnownPeers:    knownPeers,
				IPBLSSig:      [bls.SignatureLen]byte(ipBLSSig),
				AllSubnets:    requestAllSubnetIPs,
			},
		},
		compression.TypeNone,
		true,
	)
}

func (b *outMsgBuilder) GetPeerList(
	knownPeersFilter []byte,
	knownPeersSalt []byte,
	requestAllSubnetIPs bool,
) (*OutboundMessage, error) {
	knownPeers, err := bloomFilter(knownPeersFilter, knownPeersSalt)
	if err != nil {
		return nil, err
	}

	return b.builder.createOutbound(
		&wire.Message{
			GetPeerList: &wire.GetPeerList{
				KnownPeers: knownPeers,
				AllSubnets: requestAllSubnetIPs,
			},
		},
		b.compressionType,
		false,
	)
}

// bloomFilter returns filter and salt as a [wire.BloomFilter]. The salt must
// have [wire.SaltLen] bytes.
func bloomFilter(filter, salt []byte) (wire.BloomFilter, error) {
	if len(salt) != wire.SaltLen {
		return wire.BloomFilter{}, fmt.Errorf("%w: bloom salt is %d bytes, not %d", errInvalidMessage, len(salt), wire.SaltLen)
	}

	return wire.BloomFilter{
		Filter: filter,
		Salt:   [wire.SaltLen]byte(salt),
	}, nil
}

func (b *outMsgBuilder) PeerList(peers []*ips.ClaimedIPPort, bypassThrottling bool) (*OutboundMessage, error) {
	claimIPPorts := make([]wire.ClaimedIPPort, len(peers))
	for i, p := range peers {
		claimIPPorts[i] = wire.ClaimedIPPort{
			X509Certificate: p.Cert.Raw,
			IPAddr:          p.AddrPort.Addr().AsSlice(),
			IPPort:          uint32(p.AddrPort.Port()),
			Timestamp:       p.Timestamp,
			Signature:       p.Signature,
			TxID:            ids.Empty[:],
		}
	}
	return b.builder.createOutbound(
		&wire.Message{
			PeerList: &wire.PeerList{
				ClaimedIPPorts: claimIPPorts,
			},
		},
		b.compressionType,
		bypassThrottling,
	)
}

func (b *outMsgBuilder) GetStateSummaryFrontier(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			GetStateSummaryFrontier: &wire.GetStateSummaryFrontier{
				ChainID:   chainID[:],
				RequestID: requestID,
				Deadline:  uint64(deadline),
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) StateSummaryFrontier(
	chainID ids.ID,
	requestID uint32,
	summary []byte,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			StateSummaryFrontier: &wire.StateSummaryFrontier{
				ChainID:   chainID[:],
				RequestID: requestID,
				Summary:   summary,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) GetAcceptedStateSummary(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	heights []uint64,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			GetAcceptedStateSummary: &wire.GetAcceptedStateSummary{
				ChainID:   chainID[:],
				RequestID: requestID,
				Deadline:  uint64(deadline),
				Heights:   heights,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) AcceptedStateSummary(
	chainID ids.ID,
	requestID uint32,
	summaryIDs []ids.ID,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			AcceptedStateSummary: &wire.AcceptedStateSummary{
				ChainID:    chainID[:],
				RequestID:  requestID,
				SummaryIDs: summaryIDs,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) GetAcceptedFrontier(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			GetAcceptedFrontier: &wire.GetAcceptedFrontier{
				ChainID:   chainID[:],
				RequestID: requestID,
				Deadline:  uint64(deadline),
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) AcceptedFrontier(
	chainID ids.ID,
	requestID uint32,
	containerID ids.ID,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			AcceptedFrontier: &wire.AcceptedFrontier{
				ChainID:     chainID[:],
				RequestID:   requestID,
				ContainerID: containerID,
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) GetAccepted(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	containerIDs []ids.ID,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			GetAccepted: &wire.GetAccepted{
				ChainID:      chainID[:],
				RequestID:    requestID,
				Deadline:     uint64(deadline),
				ContainerIDs: containerIDs,
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) Accepted(
	chainID ids.ID,
	requestID uint32,
	containerIDs []ids.ID,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			Accepted: &wire.Accepted{
				ChainID:      chainID[:],
				RequestID:    requestID,
				ContainerIDs: containerIDs,
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) GetAncestors(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	containerID ids.ID,
	engineType wire.EngineType,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			GetAncestors: &wire.GetAncestors{
				ChainID:     chainID[:],
				RequestID:   requestID,
				Deadline:    uint64(deadline),
				ContainerID: containerID,
				EngineType:  engineType,
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) Ancestors(
	chainID ids.ID,
	requestID uint32,
	containers [][]byte,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			Ancestors: &wire.Ancestors{
				ChainID:    chainID[:],
				RequestID:  requestID,
				Containers: containers,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) Get(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	containerID ids.ID,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			Get: &wire.Get{
				ChainID:     chainID[:],
				RequestID:   requestID,
				Deadline:    uint64(deadline),
				ContainerID: containerID,
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) Put(
	chainID ids.ID,
	requestID uint32,
	container []byte,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			Put: &wire.Put{
				ChainID:   chainID[:],
				RequestID: requestID,
				Container: container,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) PushQuery(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	container []byte,
	requestedHeight uint64,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			PushQuery: &wire.PushQuery{
				ChainID:         chainID[:],
				RequestID:       requestID,
				Deadline:        uint64(deadline),
				Container:       container,
				RequestedHeight: requestedHeight,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) PullQuery(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	containerID ids.ID,
	requestedHeight uint64,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			PullQuery: &wire.PullQuery{
				ChainID:         chainID[:],
				RequestID:       requestID,
				Deadline:        uint64(deadline),
				ContainerID:     containerID,
				RequestedHeight: requestedHeight,
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) Chits(
	chainID ids.ID,
	requestID uint32,
	preferredID ids.ID,
	preferredIDAtHeight ids.ID,
	acceptedID ids.ID,
	acceptedHeight uint64,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			Chits: &wire.Chits{
				ChainID:             chainID[:],
				RequestID:           requestID,
				PreferredID:         preferredID,
				PreferredIDAtHeight: preferredIDAtHeight,
				AcceptedID:          acceptedID,
				AcceptedHeight:      acceptedHeight,
			},
		},
		compression.TypeNone,
		false,
	)
}

func (b *outMsgBuilder) AppRequest(
	chainID ids.ID,
	requestID uint32,
	deadline time.Duration,
	msg []byte,
) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			AppRequest: &wire.AppRequest{
				ChainID:   chainID[:],
				RequestID: requestID,
				Deadline:  uint64(deadline),
				AppBytes:  msg,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) AppResponse(chainID ids.ID, requestID uint32, msg []byte) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			AppResponse: &wire.AppResponse{
				ChainID:   chainID[:],
				RequestID: requestID,
				AppBytes:  msg,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) AppError(chainID ids.ID, requestID uint32, errorCode int32, errorMessage string) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			AppError: &wire.AppError{
				ChainID:      chainID[:],
				RequestID:    requestID,
				ErrorCode:    errorCode,
				ErrorMessage: errorMessage,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) AppGossip(chainID ids.ID, msg []byte) (*OutboundMessage, error) {
	return b.builder.createOutbound(
		&wire.Message{
			AppGossip: &wire.AppGossip{
				ChainID:  chainID[:],
				AppBytes: msg,
			},
		},
		b.compressionType,
		false,
	)
}

func (b *outMsgBuilder) SimplexMessage(msg *simplexwire.Simplex) (*OutboundMessage, error) {
	// Canoto drops a nil field. Protobuf sent a nil message as an empty one,
	// and Simplex relies on that for a replication response at genesis.
	if msg == nil {
		msg = &simplexwire.Simplex{}
	}

	return b.builder.createOutbound(
		&wire.Message{
			Simplex: msg,
		},
		b.compressionType,
		false,
	)
}
