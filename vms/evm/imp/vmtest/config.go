// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package vmtest

import (
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/vms/evm/evmclient"
	"github.com/ava-labs/avalanchego/vms/evm/imp/vmconfig"
)

// An ethClientSUT is a VM's SUT that can be queried over RPC.
type ethClientSUT interface {
	EthClient() *evmclient.Client
}

// TestConfigResolvePendingToLastExecuted tests that the VM created by newSUT
// honours [vmconfig.Config.ResolvePendingToLastExecuted].
func TestConfigResolvePendingToLastExecuted[C any, S ethClientSUT](
	t *testing.T,
	newSUT NewSUT[C, S],
) {
	// This test only exercises plumbing of the config. A full test of
	// functionality is performed in the SAE code.

	tests := []struct {
		name         string
		opt          func(*vmconfig.Config)
		wantResolved bool
	}{
		{
			name:         "default_config",
			opt:          func(*vmconfig.Config) {},
			wantResolved: true,
		},
		{
			name: "explicitly_enable_mapping",
			opt: func(c *vmconfig.Config) {
				c.ResolvePendingToLastExecuted = true
			},
			wantResolved: true,
		},
		{
			name: "explicitly_disable_mapping",
			opt: func(c *vmconfig.Config) {
				c.ResolvePendingToLastExecuted = false
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := common.Address{'S', 't', 'e', 'p', 'h', 'e', 'n'}
			code := []byte{42}

			ctx, sut := newSUT(t,
				WithAccount[C](addr, types.Account{
					Code: code,
				}),
				WithVMConfig[C](tt.opt),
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
