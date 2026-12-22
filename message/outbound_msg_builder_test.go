// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"net/netip"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/utils/compression"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/timer/mockable"

	simplexwire "github.com/ava-labs/avalanchego/graft/simplex/wire"
)

func Test_newOutboundBuilder(t *testing.T) {
	t.Parallel()

	mb, err := newMsgBuilder(
		prometheus.NewRegistry(),
		10*time.Second,
	)
	require.NoError(t, err)

	for _, compressionType := range []compression.Type{
		compression.TypeNone,
		compression.TypeZstd,
	} {
		t.Run(compressionType.String(), func(t *testing.T) {
			builder := newOutboundBuilder(compressionType, mb)

			outMsg, err := builder.GetAcceptedStateSummary(
				ids.GenerateTestID(),
				12345,
				time.Hour,
				[]uint64{1000, 2000},
			)
			require.NoError(t, err)
			t.Logf("outbound message with compression type %s built message with size %d", compressionType, len(outMsg.Bytes))
		})
	}
}

// Protobuf sent a nil Simplex message as an empty one. Simplex sends nil for a
// replication response at genesis, so the canoto encoding must keep that.
func TestSimplexMessageNil(t *testing.T) {
	mc, err := NewCreator(prometheus.NewRegistry(), compression.TypeNone, 10*time.Second)
	require.NoError(t, err)

	outMsg, err := mc.SimplexMessage(nil)
	require.NoError(t, err)
	wantBytes := (&wire.Message{Simplex: &simplexwire.Simplex{}}).MarshalCanoto()
	require.Equal(t, &OutboundMessage{Op: SimplexOp, Bytes: wantBytes}, outMsg)

	inMsg, err := mc.Parse(outMsg.Bytes, ids.EmptyNodeID, nil)
	require.NoError(t, err)
	require.Equal(t, &InboundMessage{
		Op:         SimplexOp,
		Message:    &simplexwire.Simplex{},
		Expiration: mockable.MaxTime,
	}, inMsg)
}

func TestOutboundMsgBuilderFixedLengths(t *testing.T) {
	mc, err := NewCreator(prometheus.NewRegistry(), compression.TypeNone, 10*time.Second)
	require.NoError(t, err)

	var (
		sig  = make([]byte, bls.SignatureLen)
		salt = make([]byte, wire.SaltLen)
	)
	handshake := func(sig, salt []byte) error {
		_, err := mc.Handshake(1, 0, netip.AddrPortFrom(netip.IPv6Loopback(), 1), "client", 1, 2, 3, 0, 0, nil, sig, nil, nil, nil, nil, salt, false)
		return err
	}
	getPeerList := func(salt []byte) error {
		_, err := mc.GetPeerList(nil, salt, false)
		return err
	}

	tests := []struct {
		name    string
		build   func() error
		wantErr error
	}{
		{
			name:  "handshake",
			build: func() error { return handshake(sig, salt) },
		},
		{
			name:    "handshake_short_bls_signature",
			build:   func() error { return handshake(sig[1:], salt) },
			wantErr: errInvalidMessage,
		},
		{
			name:    "handshake_short_salt",
			build:   func() error { return handshake(sig, salt[1:]) },
			wantErr: errInvalidMessage,
		},
		{
			name:  "get_peer_list",
			build: func() error { return getPeerList(salt) },
		},
		{
			name:    "get_peer_list_long_salt",
			build:   func() error { return getPeerList(append(salt, 0)) },
			wantErr: errInvalidMessage,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, tt.build(), tt.wantErr)
		})
	}
}
