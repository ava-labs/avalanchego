// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package cchain

import (
	"github.com/ava-labs/avalanchego/cache/lru"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/p2p/acp118"
	"github.com/ava-labs/avalanchego/vms/evm/network"
	"github.com/ava-labs/avalanchego/vms/evm/sae"

	cchainwarp "github.com/ava-labs/avalanchego/vms/evm/imp/cchain/warp"
	avalanchewarp "github.com/ava-labs/avalanchego/vms/platformvm/warp"
)

func registerWarpHandler(
	vm *sae.VM,
	network *network.Network,
	storage *cchainwarp.Storage,
	signer avalanchewarp.Signer,
) error {
	const cacheSize = 512
	handler := acp118.NewCachedHandler(
		lru.NewCache[ids.ID, []byte](cacheSize),
		cchainwarp.NewVerifier(vm, storage),
		signer,
	)
	return network.AddHandler(acp118.HandlerID, handler)
}
