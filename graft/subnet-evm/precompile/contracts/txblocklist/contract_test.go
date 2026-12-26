// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package txblocklist_test

import (
	"math/big"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/subnet-evm/core/extstate"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contracts/txblocklist"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/precompiletest"
)

func pack(tb testing.TB, name string, args ...any) []byte {
	tb.Helper()
	input, err := txblocklist.ABI.Pack(name, args...)
	require.NoErrorf(tb, err, "ABI.Pack(%q)", name)
	return input
}

func TestSetRole(t *testing.T) {
	const (
		none    = txblocklist.NoRole
		blocked = txblocklist.BlockedRole
		admin   = txblocklist.AdminRole
		manager = txblocklist.ManagerRole
	)
	var (
		otherAdmin = common.Address{0x05}
		setters    = map[txblocklist.Role]string{
			none:    "setNone",
			blocked: "setBlocked",
			admin:   "setAdmin",
			manager: "setManager",
		}
		accounts = map[txblocklist.Role]common.Address{
			none:    noRoleAddr,
			blocked: blockedAddr,
			admin:   otherAdmin,
			manager: {0x06},
		}
		config = txblocklist.NewConfig(
			new(uint64(0)),
			[]common.Address{adminAddr, otherAdmin},
			[]common.Address{blockedAddr},
			[]common.Address{managerAddr, accounts[manager]},
		)
		callers = map[string]struct {
			address common.Address
			allowed func(from, to txblocklist.Role) bool
		}{
			"admin": {adminAddr, func(_, _ txblocklist.Role) bool { return true }},
			"manager": {managerAddr, func(from, to txblocklist.Role) bool {
				return from != admin && from != manager && to != admin && to != manager
			}},
			"blocked": {common.Address{0x07}, func(_, _ txblocklist.Role) bool { return false }},
			"no_role": {common.Address{0x08}, func(_, _ txblocklist.Role) bool { return false }},
		}
	)
	config.BlockedAddresses = append(config.BlockedAddresses, callers["blocked"].address)

	var tests []precompiletest.PrecompileTest
	for name, caller := range callers {
		for from, account := range accounts {
			for to, setter := range setters {
				test := precompiletest.PrecompileTest{
					Name:        name + "_changes_" + from.String() + "_to_" + to.String(),
					Caller:      caller.address,
					Config:      config,
					InputFn:     func(tb testing.TB) []byte { return pack(tb, setter, account) },
					SuppliedGas: txblocklist.SetRoleGasCost,
				}
				if caller.allowed(from, to) {
					test.ExpectedRes = []byte{}
					test.AfterHook = func(tb testing.TB, state *extstate.StateDB) {
						require.Equal(tb, to, txblocklist.GetRole(state, account))
						requireRoleSet(tb, state, to, account, caller.address, from)
					}
				} else {
					test.ExpectedErr = txblocklist.ErrCannotModifyBlockList
					test.AfterHook = requireUnchanged(account, from)
				}
				tests = append(tests, test)
			}
		}
	}
	precompiletest.RunPrecompileTests(t, txblocklist.Module, tests)
}

func requireRoleSet(tb testing.TB, state *extstate.StateDB, role txblocklist.Role, account, sender common.Address, oldRole txblocklist.Role) {
	tb.Helper()
	logs := state.Logs()
	require.Len(tb, logs, 1)
	require.Equal(tb, txblocklist.ContractAddress, logs[0].Address)
	require.Equal(tb, []common.Hash{
		txblocklist.ABI.Events["RoleSet"].ID,
		common.BigToHash(role.Big()),
		common.BytesToHash(account[:]),
		common.BytesToHash(sender[:]),
	}, logs[0].Topics)
	require.Equal(tb, common.BigToHash(oldRole.Big()).Bytes(), logs[0].Data)
}

func requireUnchanged(account common.Address, role txblocklist.Role) func(testing.TB, *extstate.StateDB) {
	return func(tb testing.TB, state *extstate.StateDB) {
		tb.Helper()
		require.Equal(tb, role, txblocklist.GetRole(state, account))
		require.Empty(tb, state.Logs())
	}
}

// TestSetRole_Rejected covers the calls that fail for a reason other than the
// roles of the caller and the account.
func TestSetRole_Rejected(t *testing.T) {
	var tests []precompiletest.PrecompileTest
	for _, setter := range []string{"setNone", "setBlocked", "setAdmin", "setManager"} {
		tests = append(tests,
			precompiletest.PrecompileTest{
				Name:        setter + "_own_role",
				Caller:      adminAddr,
				Config:      testConfig(),
				InputFn:     func(tb testing.TB) []byte { return pack(tb, setter, adminAddr) },
				SuppliedGas: txblocklist.SetRoleGasCost,
				ExpectedErr: txblocklist.ErrCannotModifyOwnRole,
				AfterHook:   requireUnchanged(adminAddr, txblocklist.AdminRole),
			},
			precompiletest.PrecompileTest{
				Name:        setter + "_read_only",
				Caller:      adminAddr,
				Config:      testConfig(),
				InputFn:     func(tb testing.TB) []byte { return pack(tb, setter, noRoleAddr) },
				SuppliedGas: txblocklist.SetRoleGasCost,
				ReadOnly:    true,
				ExpectedErr: vm.ErrWriteProtection,
				AfterHook:   requireUnchanged(noRoleAddr, txblocklist.NoRole),
			},
			precompiletest.PrecompileTest{
				Name:        setter + "_out_of_gas",
				Caller:      adminAddr,
				Config:      testConfig(),
				InputFn:     func(tb testing.TB) []byte { return pack(tb, setter, noRoleAddr) },
				SuppliedGas: txblocklist.SetRoleGasCost - 1,
				ExpectedErr: vm.ErrOutOfGas,
				AfterHook:   requireUnchanged(noRoleAddr, txblocklist.NoRole),
			},
		)
	}
	precompiletest.RunPrecompileTests(t, txblocklist.Module, tests)
}

func TestReadBlockList(t *testing.T) {
	tests := []precompiletest.PrecompileTest{{
		Name:        "out_of_gas",
		Config:      testConfig(),
		InputFn:     func(tb testing.TB) []byte { return pack(tb, "readBlockList", adminAddr) },
		SuppliedGas: txblocklist.ReadBlockListGasCost - 1,
		ExpectedErr: vm.ErrOutOfGas,
	}}
	// The numbers are part of the ABI.
	for account, role := range map[common.Address]int64{
		noRoleAddr:  0,
		blockedAddr: 1,
		adminAddr:   2,
		managerAddr: 3,
	} {
		tests = append(tests, precompiletest.PrecompileTest{
			Name:        account.Hex(),
			Caller:      noRoleAddr,
			Config:      testConfig(),
			InputFn:     func(tb testing.TB) []byte { return pack(tb, "readBlockList", account) },
			SuppliedGas: txblocklist.ReadBlockListGasCost,
			ReadOnly:    true,
			ExpectedRes: common.BigToHash(big.NewInt(role)).Bytes(),
		})
	}
	precompiletest.RunPrecompileTests(t, txblocklist.Module, tests)
}
