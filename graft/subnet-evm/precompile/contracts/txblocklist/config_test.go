// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package txblocklist_test

import (
	"testing"

	"github.com/ava-labs/libevm/common"
	"go.uber.org/mock/gomock"

	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txblocklist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/precompileconfig"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/precompiletest"
)

var (
	adminAddr   = common.Address{0x01}
	managerAddr = common.Address{0x02}
	blockedAddr = common.Address{0x03}
	noRoleAddr  = common.Address{0x04}
)

func testConfig() *txblocklist.Config {
	return txblocklist.NewConfig(
		new(uint64(3)),
		[]common.Address{adminAddr},
		[]common.Address{blockedAddr},
		[]common.Address{managerAddr},
	)
}

func TestConfigVerify(t *testing.T) {
	list := []common.Address{adminAddr}
	beforeDurango := precompileconfig.NewMockChainConfig(gomock.NewController(t))
	beforeDurango.EXPECT().IsDurango(uint64(3)).Return(false)

	precompiletest.RunVerifyTests(t, map[string]precompiletest.ConfigVerifyTest{
		"valid":          {Config: testConfig()},
		"no_addresses":   {Config: txblocklist.NewConfig(new(uint64(3)), nil, nil, nil)},
		"no_timestamp":   {Config: txblocklist.NewConfig(nil, list, nil, nil)},
		"disable":        {Config: txblocklist.NewDisableConfig(new(uint64(3)))},
		"before_durango": {Config: testConfig(), ChainConfig: beforeDurango, ExpectedError: txblocklist.ErrCannotActivateBeforeDurango},
		"duplicate_admin": {
			Config:        txblocklist.NewConfig(new(uint64(3)), []common.Address{adminAddr, adminAddr}, nil, nil),
			ExpectedError: txblocklist.ErrDuplicateAddress,
		},
		"admin_and_blocked": {
			Config:        txblocklist.NewConfig(new(uint64(3)), list, list, nil),
			ExpectedError: txblocklist.ErrDuplicateAddress,
		},
		"admin_and_manager": {
			Config:        txblocklist.NewConfig(new(uint64(3)), list, nil, list),
			ExpectedError: txblocklist.ErrDuplicateAddress,
		},
		"blocked_and_manager": {
			Config:        txblocklist.NewConfig(new(uint64(3)), nil, list, list),
			ExpectedError: txblocklist.ErrDuplicateAddress,
		},
	})
}

func TestConfigEqual(t *testing.T) {
	var (
		ts      = new(uint64(3))
		admins  = []common.Address{adminAddr}
		blocked = []common.Address{blockedAddr}
		manager = []common.Address{managerAddr}
		other   = []common.Address{noRoleAddr}
	)
	precompiletest.RunEqualTests(t, map[string]precompiletest.ConfigEqualTest{
		"same":                {Config: testConfig(), Other: testConfig(), Expected: true},
		"nil":                 {Config: testConfig()},
		"different_type":      {Config: testConfig(), Other: precompileconfig.NewMockConfig(gomock.NewController(t))},
		"different_timestamp": {Config: testConfig(), Other: txblocklist.NewConfig(new(uint64(4)), admins, blocked, manager)},
		"different_admin":     {Config: testConfig(), Other: txblocklist.NewConfig(ts, other, blocked, manager)},
		"different_blocked":   {Config: testConfig(), Other: txblocklist.NewConfig(ts, admins, other, manager)},
		"different_manager":   {Config: testConfig(), Other: txblocklist.NewConfig(ts, admins, blocked, other)},
		"disable":             {Config: txblocklist.NewConfig(ts, nil, nil, nil), Other: txblocklist.NewDisableConfig(ts)},
	})
}
