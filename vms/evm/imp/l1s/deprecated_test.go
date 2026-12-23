// SPDX-License-Identifier: BUSL-1.1
// Copyright (C) 2026, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package l1s

// This file tests the deprecated Subnet-EVM options.
//
// TODO(JonathanOppenheimer): delete this file together with deprecated.go!

import (
	"encoding/json"
	"testing"

	"github.com/arr4n/shed/testerr"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/utils/set"
	"github.com/ava-labs/avalanchego/vms/evm/sae/rpc"
)

func TestParseConfigDeprecated(t *testing.T) {
	// with applies mod to defaultConfig() so each case asserts that the
	// deprecated option overrides the default while the rest are preserved.
	with := func(mod func(*config)) config {
		c := defaultConfig()
		mod(&c)
		return c
	}

	deprecated := func(apis ...string) *loggingtest.Record {
		if apis == nil {
			apis = []string{} // zap.Strings distinguishes nil from empty
		}
		return &loggingtest.Record{
			Level:  logging.Warn,
			Msg:    `"eth-apis" is deprecated and will be removed in the next release; set "apis" instead`,
			Fields: []zap.Field{zap.Strings("apis", apis)},
		}
	}
	removed := func(names ...string) *loggingtest.Record {
		return &loggingtest.Record{
			Level:  logging.Warn,
			Msg:    `ignoring "eth-apis" names whose methods no longer exist`,
			Fields: []zap.Field{zap.Strings("names", names)},
		}
	}

	validatorsDeprecated := &loggingtest.Record{
		Level: logging.Warn,
		Msg:   `"validators-api-enabled" is deprecated and will be removed in the next release; add or remove "validator" in "apis" instead`,
	}

	tests := []struct {
		name         string
		json         string
		want         config
		wantWarnings []*loggingtest.Record
		wantErr      testerr.Want
	}{
		{
			name: "eth_apis_all_mapped_names",
			json: `{"eth-apis":["internal-eth","internal-blockchain","internal-transaction","internal-tx-pool","internal-debug","debug-tracer","debug-file-tracer","debug-handler","eth-filter","net","web3"]}`,
			want: with(func(c *config) {
				c.APIs = rpc.AllAPIs()
				c.APIs.Add(apiValidator)
			}),
			wantWarnings: []*loggingtest.Record{
				deprecated("avalanche", "chain", "db", "filter", "logs", "net", "price", "profile", "subscription", "trace", "tx", "txpool", "validator", "web3"),
			},
		},
		{
			name: "eth_apis_subnet_evm_defaults",
			json: `{"eth-apis":["eth","eth-filter","net","web3","internal-eth","internal-blockchain","internal-transaction"]}`,
			want: with(func(c *config) {
				c.APIs = set.Of(
					rpc.APIAvalanche,
					rpc.APIChain,
					rpc.APIFilter,
					rpc.APILogs,
					rpc.APINet,
					rpc.APIPrice,
					rpc.APISubscription,
					rpc.APITx,
					rpc.APIWeb3,
					apiValidator,
				)
			}),
			wantWarnings: []*loggingtest.Record{
				deprecated("avalanche", "chain", "filter", "logs", "net", "price", "subscription", "tx", "validator", "web3"),
				removed("eth"),
			},
		},
		{
			name: "eth_apis_pre_geth_v1.10.20_names",
			json: `{"eth-apis":["internal-public-tx-pool","public-eth-filter","private-admin"]}`,
			want: with(func(c *config) {
				c.APIs = set.Of(rpc.APIFilter, rpc.APILogs, rpc.APISubscription, rpc.APITxPool, apiValidator)
			}),
			wantWarnings: []*loggingtest.Record{
				deprecated("filter", "logs", "subscription", "txpool", "validator"),
				removed("private-admin"),
			},
		},
		{
			name: "eth_apis_only_removed_services",
			json: `{"eth-apis":["admin","internal-personal"]}`,
			want: with(func(c *config) { c.APIs = set.Of(apiValidator) }),
			wantWarnings: []*loggingtest.Record{
				deprecated("validator"),
				removed("admin", "internal-personal"),
			},
		},
		{
			name: "eth_apis_combined_with_unrecognized_option",
			json: `{"eth-apis":["web3"],"rpc-gas-cap":50}`,
			want: with(func(c *config) { c.APIs = set.Of(rpc.APIWeb3, apiValidator) }),
			wantWarnings: []*loggingtest.Record{
				{
					Level:  logging.Warn,
					Msg:    "ignoring unrecognized config options",
					Fields: []zap.Field{zap.Strings("options", []string{"rpc-gas-cap"})},
				},
				deprecated("validator", "web3"),
			},
		},
		{
			name: "eth_apis_superseded_by_apis",
			json: `{"eth-apis":["bogus"],"apis":["net","web3"]}`,
			want: with(func(c *config) { c.APIs = set.Of(rpc.APINet, rpc.APIWeb3) }),
			wantWarnings: []*loggingtest.Record{{
				Level: logging.Warn,
				Msg:   `ignoring deprecated "eth-apis" because "apis" is set; "eth-apis" will be removed in the next release`,
			}},
		},
		{
			name: "validators_api_disabled",
			json: `{"validators-api-enabled":false}`,
			want: with(func(c *config) { c.APIs.Remove(apiValidator) }),
			wantWarnings: []*loggingtest.Record{
				validatorsDeprecated,
			},
		},
		{
			name: "validators_api_disabled_with_eth_apis",
			json: `{"eth-apis":["web3"],"validators-api-enabled":false}`,
			want: with(func(c *config) { c.APIs = set.Of(rpc.APIWeb3) }),
			wantWarnings: []*loggingtest.Record{
				validatorsDeprecated,
				deprecated("web3"),
			},
		},
		{
			name: "validators_api_superseded_by_apis",
			json: `{"validators-api-enabled":false,"apis":["net"]}`,
			want: with(func(c *config) { c.APIs = set.Of(rpc.APINet) }),
			wantWarnings: []*loggingtest.Record{{
				Level: logging.Warn,
				Msg:   `ignoring deprecated "validators-api-enabled" because "apis" is set; "validators-api-enabled" will be removed in the next release`,
			}},
		},
		{
			name:    "eth_apis_unknown_name",
			json:    `{"eth-apis":["bogus"]}`,
			wantErr: testerr.Is(errUnknownLegacyEthAPI),
		},
		{
			name:    "eth_apis_not_an_array",
			json:    `{"eth-apis":5}`,
			wantErr: errIsType[*json.UnmarshalTypeError](),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Logf("parsing config:\n%s", test.json)
			log := loggingtest.NewRecorder(logging.Warn)
			got, err := parseConfig(&snow.Context{Log: log}, []byte(test.json))
			if diff := testerr.Diff(err, test.wantErr); diff != "" {
				t.Errorf("parseConfig(...) error (-want +got)\n%s", diff)
			}
			require.Equal(t, test.want, got, "parseConfig(...)")
			require.Equal(t, test.wantWarnings, log.Records, "parseConfig(...) logs")
		})
	}
}
