// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package cchain

import (
	"testing"
	"time"

	"github.com/arr4n/shed/testerr"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/vms/components/gas"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
	"github.com/ava-labs/avalanchego/vms/evm/imp/vmconfig"
	"github.com/ava-labs/avalanchego/vms/evm/saedb"
)

func TestParseConfig(t *testing.T) {
	// with applies mod to defaultConfig() so each override case asserts that its
	// JSON field overrides the default while the rest are preserved.
	with := func(mod func(*config)) config {
		c := defaultConfig()
		mod(&c)
		return c
	}

	tests := []struct {
		name         string
		json         string
		networkID    uint32
		want         config
		wantWarnings []*loggingtest.Record
		wantErr      testerr.Want
	}{
		// Block building
		{
			name: "block_building/min_price_target",
			json: `{"min-price-target":1000}`,
			want: with(func(c *config) { c.PriceTarget = new(gas.Price(1000)) }),
		},
		{
			// An explicit 0 is a vote for the minimum, distinct from an absent
			// field, which is no vote.
			name: "block_building/min_price_target_explicit_zero",
			json: `{"min-price-target":0}`,
			want: with(func(c *config) { c.PriceTarget = new(gas.Price) }),
		},
		{
			name: "block_building/gas_target",
			json: `{"gas-target":1000}`,
			want: with(func(c *config) { c.GasTarget = new(gas.Gas(1000)) }),
		},
		{
			name: "block_building/external_builder",
			json: `{"block-builder-address":"127.0.0.1:9660","block-builder-timeout":"150ms"}`,
			want: with(func(c *config) {
				c.BlockBuilderAddress = "127.0.0.1:9660"
				c.BlockBuilderTimeout = vmconfig.Duration{Duration: 150 * time.Millisecond}
			}),
		},

		// State & trie
		{
			name:      "state/hash_commit_interval_production_network",
			json:      `{"commit-interval":256}`,
			networkID: constants.MainnetID,
			wantErr:   testerr.Is(errProductionCommitInterval),
		},
		{
			name:      "state/production_firewood",
			json:      `{"state-scheme":"firewood","commit-interval":256}`,
			networkID: constants.MainnetID,
			want: with(func(c *config) {
				c.StateScheme = firewood.Scheme
				c.CommitInterval = 256
			}),
		},

		// All active fields
		{
			name: "all_active_fields",
			json: `{
				"min-price-target":500,
				"gas-target":1500
			}`,
			want: with(func(c *config) {
				c.PriceTarget = new(gas.Price(500))
				c.GasTarget = new(gas.Gas(1500))
			}),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Logf("parsing config:\n%s", test.json)
			log := loggingtest.NewRecorder(logging.Warn)
			snowCtx := &snow.Context{NetworkID: test.networkID, Log: log}
			got, err := parseConfig(snowCtx, []byte(test.json))
			if diff := testerr.Diff(err, test.wantErr); diff != "" {
				t.Errorf("parseConfig(...) error (-want +got)\n%s", diff)
			}
			require.Equal(t, test.want, got, "parseConfig(...)")
			require.Equal(t, test.wantWarnings, log.Records, "parseConfig(...) logs")
		})
	}
}

func TestConfigStateSyncInterval(t *testing.T) {
	tests := []struct {
		name           string
		networkID      uint32
		scheme         string
		commitInterval uint64
		want           uint64 // summary interval
	}{
		{
			name:           "custom_network",
			networkID:      constants.UnitTestID,
			scheme:         rawdb.HashScheme,
			commitInterval: 256,
			want:           256,
		},
		{
			name:           "mainnet",
			networkID:      constants.MainnetID,
			scheme:         rawdb.HashScheme,
			commitInterval: 256,
			want:           saedb.DefaultCommitInterval,
		},
		{
			name:           "fuji",
			networkID:      constants.FujiID,
			scheme:         rawdb.HashScheme,
			commitInterval: 256,
			want:           saedb.DefaultCommitInterval,
		},
		{
			name:           "mainnet_firewood",
			networkID:      constants.MainnetID,
			scheme:         firewood.Scheme,
			commitInterval: 1,
			want:           saedb.DefaultCommitInterval,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := defaultConfig()
			c.StateScheme = tt.scheme
			c.CommitInterval = tt.commitInterval

			got := c.stateSyncConfig(tt.networkID)
			require.Equal(t, tt.want, got.SummaryInterval, "%T.stateSyncConfig(%d).SummaryInterval", c, tt.networkID)
			require.Equal(t, tt.commitInterval, got.DBConfig.CommitInterval, "%T.stateSyncConfig(%d).DBConfig.CommitInterval", c, tt.networkID)
		})
	}
}

func TestConfigResolvePendingToLastExecuted(t *testing.T) {
	// This test only exercises plumbing of the config. A full test of
	// functionality is performed in the SAE code.

	tests := []struct {
		name         string
		opt          func(*sutConfig)
		wantResolved bool
	}{
		{
			name:         "default_config",
			opt:          func(*sutConfig) {},
			wantResolved: true,
		},
		{
			name: "explicitly_enable_mapping",
			opt: func(c *sutConfig) {
				c.vmConfig.ResolvePendingToLastExecuted = true
			},
			wantResolved: true,
		},
		{
			name: "explicitly_disable_mapping",
			opt: func(c *sutConfig) {
				c.vmConfig.ResolvePendingToLastExecuted = false
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := common.Address{'S', 't', 'e', 'p', 'h', 'e', 'n'}
			code := []byte{42}

			ctx, sut := newSUT(t,
				withAccount(addr, types.Account{
					Code: code,
				}),
				options.Func[sutConfig](tt.opt),
			)

			got, err := sut.EthClient().PendingCodeAt(ctx, addr)
			if !tt.wantResolved {
				require.ErrorContainsf(t, err, "pending", "%T.PendingCodeAt(%v)", sut.EthClient(), addr)
				return
			}
			require.NoErrorf(t, err, "%T.PendingCodeAt(%v)", sut.EthClient(), addr)
			assert.Equalf(t, code, got, "%T.PendingCodeAt(%v)", sut.EthClient(), addr)
		})
	}
}
