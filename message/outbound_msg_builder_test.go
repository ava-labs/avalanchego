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
//
// TODO remove this case where simplex sends nil messages.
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

// TODO remove these tests once we use fixed-length arrays in the apis that accept salts.
var saltLenTests = []struct {
	name    string
	salt    []byte
	wantErr error
}{
	{
		name: "valid",
		salt: make([]byte, wire.SaltLen),
	},
	{
		name:    "short",
		salt:    make([]byte, wire.SaltLen-1),
		wantErr: errInvalidMessage,
	},
	{
		name:    "long",
		salt:    make([]byte, wire.SaltLen+1),
		wantErr: errInvalidMessage,
	},
}

func TestHandshake(t *testing.T) {
	mc, err := NewCreator(prometheus.NewRegistry(), compression.TypeNone, 10*time.Second)
	require.NoError(t, err)

	for _, tt := range saltLenTests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := mc.Handshake(1, 0, netip.AddrPortFrom(netip.IPv6Loopback(), 1), "client", 1, 2, 3, 0, 0, nil, [bls.SignatureLen]byte{}, nil, nil, nil, nil, tt.salt, false)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestGetPeerList(t *testing.T) {
	mc, err := NewCreator(prometheus.NewRegistry(), compression.TypeNone, 10*time.Second)
	require.NoError(t, err)

	for _, tt := range saltLenTests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := mc.GetPeerList(nil, tt.salt, false)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
