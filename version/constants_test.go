// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package version

import (
	"testing"

	"github.com/stretchr/testify/require"

	_ "embed"

	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/utils/constants"
)

//go:embed current.txt
var currentFile string

func TestCurrentRPCChainVMCompatible(t *testing.T) {
	compatibleVersions := RPCChainVMProtocolCompatibility[RPCChainVMProtocol]
	require.Contains(t, compatibleVersions, Current.Semantic())
}

func TestCurrentFileMatchesCurrent(t *testing.T) {
	require.Equal(t, Current.Semantic(), currentFile, "current.txt")
}

// Scheduling an upgrade on Fuji or Mainnet increases the minor version, so the
// network with the latest upgrade MUST require the current minor version.
func TestGetCompatibilityProductionNetworks(t *testing.T) {
	mainnet := GetCompatibility(constants.MainnetID, upgrade.Mainnet)
	fuji := GetCompatibility(constants.FujiID, upgrade.Fuji)

	latest := mainnet
	if fuji.UpgradeTime.After(mainnet.UpgradeTime) {
		latest = fuji
	}
	require.Equal(t, Current.Minor, latest.MinCompatibleAfterUpgrade.Minor)
}
