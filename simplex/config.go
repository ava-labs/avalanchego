// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/message"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/snow/networking/sender"
	"github.com/ava-labs/avalanchego/snow/validators"
	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/utils/logging"
)

// Config wraps all the parameters needed for a simplex engine
type Config struct {
	Ctx SimplexChainContext
	Log logging.Logger

	Sender             sender.ExternalSender
	OutboundMsgBuilder message.OutboundMsgBuilder

	VM block.ChainVM

	// used to query the pchain valida
	State validators.State

	// used to know hwen to build a block
	PChainProgressWaiter PChainProgressWaiter

	DB database.KeyValueReaderWriter

	// WalDirectory is the directory used to write and read simplex WALs
	WalDirectory string

	// SignBLS is the signing function used for this node to sign messages.
	// SignBLS SignFunc

	// Parameters passed in by the subnet configuration
	Params simplex.ParameterConfig

	// UpgradeConfig is the network upgrade schedule, used to compute ICM epochs.
	UpgradeConfig upgrade.Config
}

// Context is information about the current execution.
type SimplexChainContext struct {
	// NodeID is the ID of this node
	NodeID ids.NodeID

	// ChainID is the ID of the chain this context exists within.
	ChainID ids.ID

	// SubnetID is the ID of the subnet this context exists within.
	SubnetID ids.ID

	// Network is the ID of the network this context exists within.
	NetworkID uint32
}

// Changes
/**

- recordSize method should return uint64

- PlatformChain interface changes

- Wal Creator (can be built off master)
- Create the PlatformChain interface (can be built off master)

- Comm changes (can )

- Block changes

- Block Builder Changes

- Storage changes + api interface change in graft/simplex/config.go

- VM Changes

- Sets the Config in /simplex

- Wires the engine with the instance struct

- Removes the config from /config, and /snow/simplex/parameters.
- Sets the proper config in the simplex graftpackage
- subnets config changes



UNsure: tmp crypto and inbound.go
**/
