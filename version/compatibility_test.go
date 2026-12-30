// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package version

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/upgrade/upgradetest"
)

func TestCompatible(t *testing.T) {
	beforeHelicon := upgradetest.GetConfig(upgrade.Granite)
	afterHelicon := upgradetest.GetConfig(upgrade.Helicon)
	tests := []struct {
		name     string
		peer     *Application
		upgrades upgrade.Config
		want     bool
	}{
		{
			name:     "minimum_before_upgrade",
			peer:     &Application{Name: Client, Major: 1, Minor: 14, Patch: 0},
			upgrades: beforeHelicon,
			want:     true,
		},
		{
			name:     "below_minimum_before_upgrade",
			peer:     &Application{Name: Client, Major: 1, Minor: 13, Patch: 5},
			upgrades: beforeHelicon,
			want:     false,
		},
		{
			name:     "minimum_after_upgrade",
			peer:     &Application{Name: Client, Major: 1, Minor: 15, Patch: 0},
			upgrades: afterHelicon,
			want:     true,
		},
		{
			name:     "below_minimum_after_upgrade",
			peer:     &Application{Name: Client, Major: 1, Minor: 14, Patch: 2},
			upgrades: afterHelicon,
			want:     false,
		},
		{
			name:     "current_with_latest_upgrade",
			peer:     Current,
			upgrades: upgradetest.GetConfig(upgrade.Latest),
			want:     true,
		},
		{
			name:     "newer_minor_version",
			peer:     &Application{Name: Client, Major: Current.Major, Minor: Current.Minor + 1, Patch: 0},
			upgrades: afterHelicon,
			want:     true,
		},
		{
			name:     "newer_major_version",
			peer:     &Application{Name: Client, Major: Current.Major + 1, Minor: 0, Patch: 0},
			upgrades: afterHelicon,
			want:     false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, Compatible(tt.peer, tt.upgrades))
		})
	}
}
