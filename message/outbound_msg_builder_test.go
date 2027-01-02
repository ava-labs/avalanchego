// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/wire"
	"github.com/ava-labs/avalanchego/utils/compression"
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
