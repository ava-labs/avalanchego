// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"net"
	"os"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/utils/compression"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
)

var (
	dummyNodeID             = ids.EmptyNodeID
	dummyOnFinishedHandling = func() {}
)

// Benchmarks marshal-ing "Handshake" message.
//
// e.g.,
//
//	$ go install -v golang.org/x/tools/cmd/benchcmp@latest
//	$ go install -v golang.org/x/perf/cmd/benchstat@latest
//
//	$ go test -run=NONE -bench=BenchmarkMarshalHandshake > /tmp/cpu.before.txt
//	$ USE_BUILDER=true go test -run=NONE -bench=BenchmarkMarshalHandshake > /tmp/cpu.after.txt
//	$ benchcmp /tmp/cpu.before.txt /tmp/cpu.after.txt
//	$ benchstat -alpha 0.03 -geomean /tmp/cpu.before.txt /tmp/cpu.after.txt
//
//	$ go test -run=NONE -bench=BenchmarkMarshalHandshake -benchmem > /tmp/mem.before.txt
//	$ USE_BUILDER=true go test -run=NONE -bench=BenchmarkMarshalHandshake -benchmem > /tmp/mem.after.txt
//	$ benchcmp /tmp/mem.before.txt /tmp/mem.after.txt
//	$ benchstat -alpha 0.03 -geomean /tmp/mem.before.txt /tmp/mem.after.txt
func BenchmarkMarshalHandshake(b *testing.B) {
	require := require.New(b)

	id := ids.GenerateTestID()
	msg := wire.Message{
		Handshake: &wire.Handshake{
			NetworkID:      uint32(1337),
			MyTime:         uint64(time.Now().Unix()),
			IPAddr:         []byte(net.IPv4(1, 2, 3, 4).To16()),
			IPPort:         0,
			IPSigningTime:  uint64(time.Now().Unix()),
			IPNodeIDSig:    []byte{'y', 'e', 'e', 't'},
			TrackedSubnets: []ids.ID{id},
			IPBLSSig:       [bls.SignatureLen]byte{'y', 'e', 'e', 't', '2'},
		},
	}
	msgLen := len(msg.MarshalCanoto())

	useBuilder := os.Getenv("USE_BUILDER") != ""

	codec, err := newMsgBuilder(prometheus.NewRegistry(), 10*time.Second)
	require.NoError(err)

	b.Logf("canoto length %d-byte (use builder %v)", msgLen, useBuilder)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if useBuilder {
			_, err = codec.createOutbound(&msg, compression.TypeNone, false)
			require.NoError(err)
		} else {
			_ = msg.MarshalCanoto()
		}
	}
}

// Benchmarks unmarshal-ing "Version" message.
//
// e.g.,
//
//	$ go install -v golang.org/x/tools/cmd/benchcmp@latest
//	$ go install -v golang.org/x/perf/cmd/benchstat@latest
//
//	$ go test -run=NONE -bench=BenchmarkUnmarshalHandshake > /tmp/cpu.before.txt
//	$ USE_BUILDER=true go test -run=NONE -bench=BenchmarkUnmarshalHandshake > /tmp/cpu.after.txt
//	$ benchcmp /tmp/cpu.before.txt /tmp/cpu.after.txt
//	$ benchstat -alpha 0.03 -geomean /tmp/cpu.before.txt /tmp/cpu.after.txt
//
//	$ go test -run=NONE -bench=BenchmarkUnmarshalHandshake -benchmem > /tmp/mem.before.txt
//	$ USE_BUILDER=true go test -run=NONE -bench=BenchmarkUnmarshalHandshake -benchmem > /tmp/mem.after.txt
//	$ benchcmp /tmp/mem.before.txt /tmp/mem.after.txt
//	$ benchstat -alpha 0.03 -geomean /tmp/mem.before.txt /tmp/mem.after.txt
func BenchmarkUnmarshalHandshake(b *testing.B) {
	require := require.New(b)

	b.StopTimer()

	id := ids.GenerateTestID()
	msg := wire.Message{
		Handshake: &wire.Handshake{
			NetworkID:      uint32(1337),
			MyTime:         uint64(time.Now().Unix()),
			IPAddr:         []byte(net.IPv4(1, 2, 3, 4).To16()),
			IPPort:         0,
			IPSigningTime:  uint64(time.Now().Unix()),
			IPNodeIDSig:    []byte{'y', 'e', 'e', 't'},
			TrackedSubnets: []ids.ID{id},
			IPBLSSig:       [bls.SignatureLen]byte{'y', 'e', 'e', 't', '2'},
		},
	}

	rawMsg := msg.MarshalCanoto()

	useBuilder := os.Getenv("USE_BUILDER") != ""
	codec, err := newMsgBuilder(prometheus.NewRegistry(), 10*time.Second)
	require.NoError(err)

	b.StartTimer()
	for i := 0; i < b.N; i++ {
		if useBuilder {
			_, err = codec.parseInbound(rawMsg, dummyNodeID, dummyOnFinishedHandling)
			require.NoError(err)
		} else {
			var msg wire.Message
			require.NoError(msg.UnmarshalCanoto(rawMsg))
		}
	}
}
