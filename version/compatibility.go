// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package version

import (
	"time"

	"github.com/ava-labs/avalanchego/upgrade"
)

// Compatible returns whether a node running [Current] can currently connect to
// peer, on a network with the provided upgrade schedule.
func Compatible(peer *Application, upgrades upgrade.Config) bool {
	if peer.Major > Current.Major {
		return false
	}
	return peer.Compare(minCompatible(upgrades)) >= 0
}

// minCompatible returns the first version that supports every active upgrade.
//
// The release that first supports an upgrade MUST be v1.N.0, where N is the
// value of its [upgrade.Upgrade]. N is capped at the minor version of [Current]
// because test networks can activate an upgrade before that release.
func minCompatible(upgrades upgrade.Config) *Application {
	latest := upgrades.LatestActivated(time.Now())
	return &Application{
		Name:  Client,
		Major: 1,
		Minor: min(int(latest), Current.Minor),
		Patch: 0,
	}
}
