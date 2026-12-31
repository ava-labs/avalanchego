// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package upgrade_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/upgrade/upgradetest"

	. "github.com/ava-labs/avalanchego/upgrade"
)

func TestValidDefaultUpgrades(t *testing.T) {
	tests := []struct {
		name    string
		upgrade Config
	}{
		{
			name:    "Default",
			upgrade: Default,
		},
		{
			name:    "Fuji",
			upgrade: Fuji,
		},
		{
			name:    "Mainnet",
			upgrade: Mainnet,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, tt.upgrade.Validate())
		})
	}
}

func TestInvalidUpgrade(t *testing.T) {
	now := time.Now()
	upgrade := Config{
		ApricotPhase1Time: now,
		ApricotPhase2Time: now.Add(-1 * time.Second),
	}

	err := upgrade.Validate()
	require.ErrorIs(t, err, ErrInvalidUpgradeTimes)
}

func TestLatestTime(t *testing.T) {
	now := time.Now()
	c := upgradetest.GetConfigWithUpgradeTime(Latest, now)
	require.Equal(t, now, c.LatestTime())
}

func TestLatestScheduledTime(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name   string
		config Config
		want   time.Time
	}{
		{
			name:   "latest_upgrade_scheduled",
			config: upgradetest.GetConfigWithUpgradeTime(Latest, now),
			want:   now,
		},
		{
			name:   "latest_upgrade_unscheduled",
			config: upgradetest.GetConfigWithUpgradeTime(Latest-1, now),
			want:   now,
		},
		{
			name:   "all_upgrades_unscheduled",
			config: upgradetest.GetConfig(NoUpgrades),
			want:   UnscheduledActivationTime,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, tt.config.LatestScheduledTime())
		})
	}
}
