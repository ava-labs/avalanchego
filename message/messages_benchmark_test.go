// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"net"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/utils/compression"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
)

// BenchmarkMarshalHandshake measures encoding a Handshake message, both with
// the codec alone and through the message builder.
func BenchmarkMarshalHandshake(b *testing.B) {
	msg := wire.Message{
		Handshake: &wire.Handshake{
			NetworkID:      uint32(1337),
			MyTime:         uint64(time.Now().Unix()),
			IPAddr:         []byte(net.IPv4(1, 2, 3, 4).To16()),
			IPPort:         0,
			IPSigningTime:  uint64(time.Now().Unix()),
			IPNodeIDSig:    []byte{'y', 'e', 'e', 't'},
			TrackedSubnets: []ids.ID{ids.GenerateTestID()},
			IPBLSSig:       [bls.SignatureLen]byte{'y', 'e', 'e', 't', '2'},
		},
	}

	builder, err := newMsgBuilder(prometheus.NewRegistry(), 10*time.Second)
	require.NoError(b, err)

	b.Run("codec", func(b *testing.B) {
		for b.Loop() {
			_ = msg.MarshalCanoto()
		}
	})
	b.Run("builder", func(b *testing.B) {
		for b.Loop() {
			_, _ = builder.createOutbound(&msg, compression.TypeNone, false)
		}
	})
}

// BenchmarkUnmarshalHandshake measures decoding a Handshake message, both with
// the codec alone and through the message builder.
func BenchmarkUnmarshalHandshake(b *testing.B) {
	msg := wire.Message{
		Handshake: &wire.Handshake{
			NetworkID:      uint32(1337),
			MyTime:         uint64(time.Now().Unix()),
			IPAddr:         []byte(net.IPv4(1, 2, 3, 4).To16()),
			IPPort:         0,
			IPSigningTime:  uint64(time.Now().Unix()),
			IPNodeIDSig:    []byte{'y', 'e', 'e', 't'},
			TrackedSubnets: []ids.ID{ids.GenerateTestID()},
			IPBLSSig:       [bls.SignatureLen]byte{'y', 'e', 'e', 't', '2'},
		},
	}

	rawMsg := msg.MarshalCanoto()

	builder, err := newMsgBuilder(prometheus.NewRegistry(), 10*time.Second)
	require.NoError(b, err)

	b.Run("codec", func(b *testing.B) {
		for b.Loop() {
			var msg wire.Message
			_ = msg.UnmarshalCanoto(rawMsg)
		}
	})
	b.Run("builder", func(b *testing.B) {
		var (
			dummyNodeID             = ids.EmptyNodeID
			dummyOnFinishedHandling = func() {}
		)
		for b.Loop() {
			_, _ = builder.parseInbound(rawMsg, dummyNodeID, dummyOnFinishedHandling)
		}
	})
}
