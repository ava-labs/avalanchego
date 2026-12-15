// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package random_network

import (
	"github.com/ava-labs/avalanchego/graft/simplex/wire"
)

func NewProtocolMetadata(round, seq uint64, prev wire.Digest) wire.ProtocolMetadata {
	return wire.ProtocolMetadata{
		Round: round,
		Seq:   seq,
		Prev:  prev,
	}
}
