// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/StephenButtolph/canoto"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/staking"
	"github.com/ava-labs/avalanchego/utils/compression"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"

	simplexwire "github.com/ava-labs/avalanchego/graft/simplex/wire"
)

func TestMessage(t *testing.T) {
	t.Parallel()

	mb, err := newMsgBuilder(
		prometheus.NewRegistry(),
		5*time.Second,
	)
	require.NoError(t, err)

	testID := ids.GenerateTestID()
	compressibleContainers := [][]byte{
		bytes.Repeat([]byte{0}, 100),
		bytes.Repeat([]byte{0}, 32),
		bytes.Repeat([]byte{0}, 32),
	}

	testCertRaw, testKeyRaw, err := staking.NewCertAndKeyBytes()
	require.NoError(t, err)

	testTLSCert, err := staking.LoadTLSCertFromBytes(testKeyRaw, testCertRaw)
	require.NoError(t, err)

	nowUnix := time.Now().Unix()

	tests := []struct {
		desc             string
		op               Op
		msg              *wire.Message
		compressionType  compression.Type
		bypassThrottling bool
		bytesSaved       bool // if true, outbound message saved bytes must be non-zero
		wantErr          error
	}{
		{
			desc: "ping message with no compression no uptime",
			op:   PingOp,
			msg: &wire.Message{
				Ping: &wire.Ping{},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "pong message with no compression",
			op:   PongOp,
			msg: &wire.Message{
				Pong: &wire.Pong{},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "ping message with no compression and uptime",
			op:   PingOp,
			msg: &wire.Message{
				Ping: &wire.Ping{
					Uptime: 100,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "Handshake message with no compression",
			op:   HandshakeOp,
			msg: &wire.Message{
				Handshake: &wire.Handshake{
					NetworkID:      uint32(1337),
					MyTime:         uint64(nowUnix),
					IPAddr:         []byte(net.IPv6zero),
					IPPort:         9651,
					IPSigningTime:  uint64(nowUnix),
					IPNodeIDSig:    []byte{'y', 'e', 'e', 't'},
					TrackedSubnets: []ids.ID{testID},
					IPBLSSig:       [bls.SignatureLen]byte{'y', 'e', 'e', 't', '2'},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "get_peer_list message with no compression",
			op:   GetPeerListOp,
			msg: &wire.Message{
				GetPeerList: &wire.GetPeerList{
					KnownPeers: wire.BloomFilter{
						Filter: make([]byte, 2048),
						Salt:   [wire.SaltLen]byte{1},
					},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: false,
			bytesSaved:       false,
		},
		{
			desc: "get_peer_list message with zstd compression",
			op:   GetPeerListOp,
			msg: &wire.Message{
				GetPeerList: &wire.GetPeerList{
					KnownPeers: wire.BloomFilter{
						Filter: make([]byte, 2048),
						Salt:   [wire.SaltLen]byte{1},
					},
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: false,
			bytesSaved:       true,
		},
		{
			desc: "peer_list message with no compression",
			op:   PeerListOp,
			msg: &wire.Message{
				PeerList: &wire.PeerList{
					ClaimedIPPorts: []wire.ClaimedIPPort{
						{
							X509Certificate: testTLSCert.Certificate[0],
							IPAddr:          []byte(net.IPv4zero),
							IPPort:          10,
							Timestamp:       1,
							Signature:       []byte{0},
						},
					},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "peer_list message with zstd compression",
			op:   PeerListOp,
			msg: &wire.Message{
				PeerList: &wire.PeerList{
					ClaimedIPPorts: []wire.ClaimedIPPort{
						{
							X509Certificate: testTLSCert.Certificate[0],
							IPAddr:          []byte(net.IPv6zero),
							IPPort:          9651,
							Timestamp:       uint64(nowUnix),
							Signature:       compressibleContainers[0],
						},
					},
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "get_state_summary_frontier message with no compression",
			op:   GetStateSummaryFrontierOp,
			msg: &wire.Message{
				GetStateSummaryFrontier: &wire.GetStateSummaryFrontier{
					ChainID:   testID[:],
					RequestID: 1,
					Deadline:  1,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "state_summary_frontier message with no compression",
			op:   StateSummaryFrontierOp,
			msg: &wire.Message{
				StateSummaryFrontier: &wire.StateSummaryFrontier{
					ChainID:   testID[:],
					RequestID: 1,
					Summary:   []byte{0},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "state_summary_frontier message with zstd compression",
			op:   StateSummaryFrontierOp,
			msg: &wire.Message{
				StateSummaryFrontier: &wire.StateSummaryFrontier{
					ChainID:   testID[:],
					RequestID: 1,
					Summary:   compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "get_accepted_state_summary message with no compression",
			op:   GetAcceptedStateSummaryOp,
			msg: &wire.Message{
				GetAcceptedStateSummary: &wire.GetAcceptedStateSummary{
					ChainID:   testID[:],
					RequestID: 1,
					Deadline:  1,
					Heights:   []uint64{0},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "get_accepted_state_summary message with zstd compression",
			op:   GetAcceptedStateSummaryOp,
			msg: &wire.Message{
				GetAcceptedStateSummary: &wire.GetAcceptedStateSummary{
					ChainID:   testID[:],
					RequestID: 1,
					Deadline:  1,
					Heights:   []uint64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "accepted_state_summary message with no compression",
			op:   AcceptedStateSummaryOp,
			msg: &wire.Message{
				AcceptedStateSummary: &wire.AcceptedStateSummary{
					ChainID:    testID[:],
					RequestID:  1,
					SummaryIDs: []ids.ID{testID, testID},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "accepted_state_summary message with zstd compression",
			op:   AcceptedStateSummaryOp,
			msg: &wire.Message{
				AcceptedStateSummary: &wire.AcceptedStateSummary{
					ChainID:    testID[:],
					RequestID:  1,
					SummaryIDs: []ids.ID{testID, testID, testID, testID, testID, testID, testID, testID, testID},
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "get_accepted_frontier message with no compression",
			op:   GetAcceptedFrontierOp,
			msg: &wire.Message{
				GetAcceptedFrontier: &wire.GetAcceptedFrontier{
					ChainID:   testID[:],
					RequestID: 1,
					Deadline:  1,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "accepted_frontier message with no compression",
			op:   AcceptedFrontierOp,
			msg: &wire.Message{
				AcceptedFrontier: &wire.AcceptedFrontier{
					ChainID:     testID[:],
					RequestID:   1,
					ContainerID: testID,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "get_accepted message with no compression",
			op:   GetAcceptedOp,
			msg: &wire.Message{
				GetAccepted: &wire.GetAccepted{
					ChainID:      testID[:],
					RequestID:    1,
					Deadline:     1,
					ContainerIDs: []ids.ID{testID, testID},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "accepted message with no compression",
			op:   AcceptedOp,
			msg: &wire.Message{
				Accepted: &wire.Accepted{
					ChainID:      testID[:],
					RequestID:    1,
					ContainerIDs: []ids.ID{testID, testID},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "get_ancestors message with no compression",
			op:   GetAncestorsOp,
			msg: &wire.Message{
				GetAncestors: &wire.GetAncestors{
					ChainID:     testID[:],
					RequestID:   1,
					Deadline:    1,
					ContainerID: testID,
					EngineType:  wire.EngineTypeDAG,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "ancestors message with no compression",
			op:   AncestorsOp,
			msg: &wire.Message{
				Ancestors: &wire.Ancestors{
					ChainID:    testID[:],
					RequestID:  12345,
					Containers: compressibleContainers,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "ancestors message with zstd compression",
			op:   AncestorsOp,
			msg: &wire.Message{
				Ancestors: &wire.Ancestors{
					ChainID:    testID[:],
					RequestID:  12345,
					Containers: compressibleContainers,
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "get message with no compression",
			op:   GetOp,
			msg: &wire.Message{
				Get: &wire.Get{
					ChainID:     testID[:],
					RequestID:   1,
					Deadline:    1,
					ContainerID: testID,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "put message with no compression",
			op:   PutOp,
			msg: &wire.Message{
				Put: &wire.Put{
					ChainID:   testID[:],
					RequestID: 1,
					Container: []byte{0},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "put message with zstd compression",
			op:   PutOp,
			msg: &wire.Message{
				Put: &wire.Put{
					ChainID:   testID[:],
					RequestID: 1,
					Container: compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "push_query message with no compression",
			op:   PushQueryOp,
			msg: &wire.Message{
				PushQuery: &wire.PushQuery{
					ChainID:   testID[:],
					RequestID: 1,
					Deadline:  1,
					Container: []byte{0},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "push_query message with zstd compression",
			op:   PushQueryOp,
			msg: &wire.Message{
				PushQuery: &wire.PushQuery{
					ChainID:   testID[:],
					RequestID: 1,
					Deadline:  1,
					Container: compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "pull_query message with no compression",
			op:   PullQueryOp,
			msg: &wire.Message{
				PullQuery: &wire.PullQuery{
					ChainID:     testID[:],
					RequestID:   1,
					Deadline:    1,
					ContainerID: testID,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "chits message with no compression",
			op:   ChitsOp,
			msg: &wire.Message{
				Chits: &wire.Chits{
					ChainID:     testID[:],
					RequestID:   1,
					PreferredID: testID,
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "app_request message with no compression",
			op:   AppRequestOp,
			msg: &wire.Message{
				AppRequest: &wire.AppRequest{
					ChainID:   testID[:],
					RequestID: 1,
					Deadline:  1,
					AppBytes:  compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "app_request message with zstd compression",
			op:   AppRequestOp,
			msg: &wire.Message{
				AppRequest: &wire.AppRequest{
					ChainID:   testID[:],
					RequestID: 1,
					Deadline:  1,
					AppBytes:  compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "app_response message with no compression",
			op:   AppResponseOp,
			msg: &wire.Message{
				AppResponse: &wire.AppResponse{
					ChainID:   testID[:],
					RequestID: 1,
					AppBytes:  compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "app_response message with zstd compression",
			op:   AppResponseOp,
			msg: &wire.Message{
				AppResponse: &wire.AppResponse{
					ChainID:   testID[:],
					RequestID: 1,
					AppBytes:  compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "app_gossip message with no compression",
			op:   AppGossipOp,
			msg: &wire.Message{
				AppGossip: &wire.AppGossip{
					ChainID:  testID[:],
					AppBytes: compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc: "app_gossip message with zstd compression",
			op:   AppGossipOp,
			msg: &wire.Message{
				AppGossip: &wire.AppGossip{
					ChainID:  testID[:],
					AppBytes: compressibleContainers[0],
				},
			},
			compressionType:  compression.TypeZstd,
			bypassThrottling: true,
			bytesSaved:       true,
		},
		{
			desc: "simplex message with no compression",
			op:   SimplexOp,
			msg: &wire.Message{
				Simplex: &simplexwire.Simplex{
					ChainID: testID[:],
					ReplicationRequest: &simplexwire.ReplicationRequest{
						Seqs:        []uint64{1, 2, 3},
						LatestRound: 1,
					},
				},
			},
			compressionType:  compression.TypeNone,
			bypassThrottling: true,
			bytesSaved:       false,
		},
		{
			desc:    "two_message_types",
			msg:     &wire.Message{Ping: &wire.Ping{}, Pong: &wire.Pong{}},
			wantErr: errInvalidMessage,
		},
		{
			desc: "two_nested_simplex_types",
			msg: &wire.Message{
				Simplex: &simplexwire.Simplex{
					Vote:         &simplexwire.Vote{},
					Finalization: &simplexwire.QuorumCertificate{},
				},
			},
			wantErr: errInvalidMessage,
		},
	}

	for _, tv := range tests {
		t.Run(tv.desc, func(t *testing.T) {
			encodedMsg, err := mb.createOutbound(tv.msg, tv.compressionType, tv.bypassThrottling)
			require.ErrorIs(t, err, tv.wantErr)
			if tv.wantErr != nil {
				return
			}

			require.Equal(t, tv.bypassThrottling, encodedMsg.BypassThrottling)
			require.Equal(t, tv.op, encodedMsg.Op)

			if bytesSaved := encodedMsg.BytesSavedCompression; tv.bytesSaved {
				require.Positive(t, bytesSaved)
			}

			parsedMsg, err := mb.parseInbound(encodedMsg.Bytes, ids.EmptyNodeID, func() {})
			require.NoError(t, err)
			require.Equal(t, tv.op, parsedMsg.Op)
		})
	}
}

// Tests the Stringer interface on inbound messages
func TestInboundMessageToString(t *testing.T) {
	t.Parallel()

	require := require.New(t)

	mb, err := newMsgBuilder(
		prometheus.NewRegistry(),
		5*time.Second,
	)
	require.NoError(err)

	// msg that will become the tested InboundMessage
	msg := &wire.Message{
		Pong: &wire.Pong{},
	}
	msgBytes := msg.MarshalCanoto()

	inboundMsg, err := mb.parseInbound(msgBytes, ids.EmptyNodeID, func() {})
	require.NoError(err)

	require.Equal("NodeID-111111111111111111116DBWJs Op: pong Message: {}", inboundMsg.String())

	internalMsg := InternalGetStateSummaryFrontierFailed(ids.EmptyNodeID, ids.Empty, 1)
	require.Equal("NodeID-111111111111111111116DBWJs Op: get_state_summary_frontier_failed Message: ChainID: 11111111111111111111111111111111LpoYY RequestID: 1", internalMsg.String())
}

func TestEmptyInboundMessage(t *testing.T) {
	t.Parallel()

	require := require.New(t)

	mb, err := newMsgBuilder(
		prometheus.NewRegistry(),
		5*time.Second,
	)
	require.NoError(err)

	msg := &wire.Message{}
	msgBytes := msg.MarshalCanoto()

	_, err = mb.parseInbound(msgBytes, ids.EmptyNodeID, func() {})
	require.ErrorIs(err, errUnknownMessageType)
}

func TestNilInboundMessage(t *testing.T) {
	t.Parallel()

	require := require.New(t)

	mb, err := newMsgBuilder(
		prometheus.NewRegistry(),
		5*time.Second,
	)
	require.NoError(err)

	msg := &wire.Message{
		Ping: &wire.Ping{},
	}
	msgBytes := msg.MarshalCanoto()

	parsedMsg, err := mb.parseInbound(msgBytes, ids.EmptyNodeID, func() {})
	require.NoError(err)

	require.IsType(&wire.Ping{}, parsedMsg.Message)
	pingMsg := parsedMsg.Message.(*wire.Ping)
	require.NotNil(pingMsg)
}

// A message that is small on the wire can allocate a lot when decoded, so Parse
// must reject it.
func TestParseMemoryLimit(t *testing.T) {
	// Each entry takes two bytes on the wire and a Go struct in memory.
	emptyPeerList := func(n int) []byte {
		msg := &wire.Message{
			PeerList: &wire.PeerList{ClaimedIPPorts: make([]wire.ClaimedIPPort, n)},
		}

		return msg.MarshalCanoto()
	}

	tests := []struct {
		name    string
		bytes   func(*testing.T) []byte
		wantErr error
	}{
		{
			name: "full_peer_list",
			bytes: func(t *testing.T) []byte {
				certBytes, keyBytes, err := staking.NewCertAndKeyBytes()
				require.NoError(t, err)
				cert, err := staking.LoadTLSCertFromBytes(keyBytes, certBytes)
				require.NoError(t, err)

				txID := ids.GenerateTestID()
				ip := &wire.ClaimedIPPort{
					X509Certificate: cert.Certificate[0],
					IPAddr:          []byte(net.IPv6zero),
					IPPort:          9651,
					Timestamp:       uint64(time.Now().Unix()),
					Signature:       make([]byte, 65),
					TxID:            txID[:],
				}
				// These records total about 2 MB, just under the maximum message size.
				ips := make([]wire.ClaimedIPPort, 5_000)
				for i := range ips {
					ips[i] = *ip
				}
				msg := &wire.Message{PeerList: &wire.PeerList{ClaimedIPPorts: ips}}

				return msg.MarshalCanoto()
			},
		},
		{
			name: "empty_peer_list",
			bytes: func(*testing.T) []byte {
				return emptyPeerList(100_000)
			},
			wantErr: canoto.ErrMemoryLimitExceeded,
		},
		{
			name: "compressed_empty_peer_list",
			bytes: func(t *testing.T) []byte {
				raw := emptyPeerList(100_000)
				require.Less(t, len(raw), constants.DefaultMaxMessageSize/2)

				zstd, err := compression.NewZstdCompressor(constants.DefaultMaxMessageSize)
				require.NoError(t, err)
				compressed, err := zstd.Compress(raw)
				require.NoError(t, err)
				msg := &wire.Message{CompressedZstd: compressed}

				return msg.MarshalCanoto()
			},
			wantErr: canoto.ErrMemoryLimitExceeded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.bytes(t)
			require.LessOrEqual(t, len(b), constants.DefaultMaxMessageSize)

			mc, err := NewCreator(prometheus.NewRegistry(), compression.TypeNone, 5*time.Second)
			require.NoError(t, err)

			_, err = mc.Parse(b, ids.EmptyNodeID, func() {})
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
