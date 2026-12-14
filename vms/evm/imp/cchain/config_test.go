// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package cchain

import (
	"testing"

	"github.com/arr4n/shed/testerr"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/vms/components/gas"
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
