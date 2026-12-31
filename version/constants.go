// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package version

import (
	"encoding/json"

	_ "embed"

	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/utils/constants"
)

const (
	Client = "avalanchego"
	// RPCChainVMProtocol should be bumped anytime changes are made which
	// require the plugin vm to upgrade to latest avalanchego release to be
	// compatible.
	RPCChainVMProtocol uint = 47

	CurrentDatabase = "v1.4.5"
	PrevDatabase    = "v1.0.0"
)

// These are globals that describe network upgrades and node versions
var (
	Current = &Application{
		Name:  Client,
		Major: 1,
		Minor: 15,
		Patch: 6,
	}

	//go:embed compatibility.json
	rpcChainVMProtocolCompatibilityBytes []byte
	// RPCChainVMProtocolCompatibility maps RPCChainVMProtocol versions to the
	// set of avalanchego versions that supported that version. This is not used
	// by avalanchego, but is useful for downstream libraries.
	RPCChainVMProtocolCompatibility map[uint][]string
)

func init() {
	err := json.Unmarshal(rpcChainVMProtocolCompatibilityBytes, &RPCChainVMProtocolCompatibility)
	if err != nil {
		panic(err)
	}
}

// GetCompatibility returns the versions that [Current] can connect to on the
// provided network.
func GetCompatibility(networkID uint32, upgrades upgrade.Config) *Compatibility {
	c := &Compatibility{
		UpgradeTime: upgrades.LatestScheduledTime(),
	}
	minorVersion := func(minor int) *Application {
		return &Application{
			Name:  Current.Name,
			Major: Current.Major,
			Minor: minor,
			Patch: 0,
		}
	}
	// Scheduling an upgrade on Mainnet or Fuji MUST update that network's
	// versions.
	switch networkID {
	case constants.MainnetID:
		c.MinCompatible = minorVersion(14)
		c.MinCompatibleAfterUpgrade = minorVersion(15)
	case constants.FujiID:
		c.MinCompatible = minorVersion(14)
		c.MinCompatibleAfterUpgrade = minorVersion(15)
	default:
		c.MinCompatible = minorVersion(Current.Minor)
		c.MinCompatibleAfterUpgrade = c.MinCompatible
	}
	return c
}
