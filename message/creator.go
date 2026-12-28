// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package message

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ava-labs/avalanchego/utils/compression"
)

// Creator builds outbound messages and parses inbound messages.
type Creator struct {
	compressionType compression.Type
	builder         *msgBuilder
}

 // NewCreator returns a [Creator] that builds outbound messages and parses inbound messages.
// messages.
//
// compressionType applies only to the message types that support compression.
// maxMessageTimeout is the upper limit on the deadline of a parsed message.
func NewCreator(
	metrics prometheus.Registerer,
	compressionType compression.Type,
	maxMessageTimeout time.Duration,
) (*Creator, error) {
	builder, err := newMsgBuilder(
		metrics,
		maxMessageTimeout,
	)
	if err != nil {
		return nil, err
	}

	return &Creator{
		compressionType: compressionType,
		builder:         builder,
	}, nil
}
