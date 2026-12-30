// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package warp

import (
	"github.com/ava-labs/avalanchego/cache/lru"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/p2p/acp118"
	"github.com/ava-labs/avalanchego/vms/evm/network"

	avalanchewarp "github.com/ava-labs/avalanchego/vms/platformvm/warp"
)

// RegisterHandler registers an ACP-118 signature request handler on net.
func RegisterHandler(net *network.Network, v acp118.Verifier, s avalanchewarp.Signer) error {
	const cacheSize = 512
	handler := acp118.NewCachedHandler(lru.NewCache[ids.ID, []byte](cacheSize), v, s)
	return net.AddHandler(acp118.HandlerID, handler)
}
