// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package txblocklist

import (
	"errors"
	"fmt"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"

	_ "embed"

	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contract"
)

const (
	// SetRoleGasCost is the cost of a role change and of its RoleSet event,
	// which has 4 topics (signature, role, account, sender) and 1 word of data.
	SetRoleGasCost = contract.WriteGasCostPerSlot + contract.LogGas + 4*contract.LogTopicGas + common.HashLength*contract.LogDataGas
	// ReadBlockListGasCost is the cost of reading one role.
	ReadBlockListGasCost = contract.ReadGasCostPerSlot
)

var (
	//go:embed ITxBlockList.abi
	rawABI string

	// ABI is the parsed ABI of ITxBlockList.
	ABI = contract.ParseABI(rawABI)

	// Precompile is the stateful precompile that reads and writes the tx block list.
	Precompile = newPrecompile()

	ErrCannotModifyBlockList = errors.New("cannot modify tx block list")
	ErrCannotModifyOwnRole   = errors.New("cannot modify own role on tx block list")
)

func newPrecompile() contract.StatefulPrecompiledContract {
	precompile, err := contract.NewStatefulPrecompileContract(nil, []*contract.StatefulPrecompileFunction{
		newSetRoleFunction("setAdmin", AdminRole),
		newSetRoleFunction("setManager", ManagerRole),
		newSetRoleFunction("setBlocked", BlockedRole),
		newSetRoleFunction("setNone", NoRole),
		contract.NewStatefulPrecompileFunction(ABI.Methods["readBlockList"].ID, readBlockList),
	})
	if err != nil {
		panic(err)
	}
	return precompile
}

func newSetRoleFunction(name string, role Role) *contract.StatefulPrecompileFunction {
	//nolint:revive // General-purpose types lose the meaning of args if unused ones are removed
	run := func(evm contract.AccessibleState, caller, addr common.Address, input []byte, suppliedGas uint64, readOnly bool) ([]byte, uint64, error) {
		remainingGas, err := contract.DeductGas(suppliedGas, SetRoleGasCost)
		if err != nil {
			return nil, 0, err
		}

		var account common.Address
		if err := ABI.UnpackInputIntoInterface(&account, name, input); err != nil {
			return nil, remainingGas, err
		}
		if readOnly {
			return nil, remainingGas, vm.ErrWriteProtection
		}
		// Each role change needs a different admin or manager as the caller.
		// Therefore the block list cannot lose its last admin, and an admin
		// cannot block itself.
		if account == caller {
			return nil, remainingGas, fmt.Errorf("%w: %s", ErrCannotModifyOwnRole, caller)
		}

		var (
			state      = evm.GetStateDB()
			callerRole = GetRole(state, caller)
			oldRole    = GetRole(state, account)
		)
		if !callerRole.canChange(oldRole, role) {
			return nil, remainingGas, fmt.Errorf("%w: %s with %s cannot change %s from %s to %s", ErrCannotModifyBlockList, caller, callerRole, account, oldRole, role)
		}

		topics, data, err := ABI.PackEvent("RoleSet", role.Big(), account, caller, oldRole.Big())
		if err != nil {
			return nil, remainingGas, err
		}
		state.AddLog(&types.Log{
			Address:     ContractAddress,
			Topics:      topics,
			Data:        data,
			BlockNumber: evm.GetBlockContext().Number().Uint64(),
		})
		setRole(state, account, role)
		return []byte{}, remainingGas, nil
	}
	return contract.NewStatefulPrecompileFunction(ABI.Methods[name].ID, run)
}

//nolint:revive // General-purpose types lose the meaning of args if unused ones are removed
func readBlockList(evm contract.AccessibleState, caller, addr common.Address, input []byte, suppliedGas uint64, readOnly bool) ([]byte, uint64, error) {
	const name = "readBlockList"
	remainingGas, err := contract.DeductGas(suppliedGas, ReadBlockListGasCost)
	if err != nil {
		return nil, 0, err
	}

	var account common.Address
	if err := ABI.UnpackInputIntoInterface(&account, name, input); err != nil {
		return nil, remainingGas, err
	}
	output, err := ABI.PackOutput(name, GetRole(evm.GetStateDB(), account).Big())
	return output, remainingGas, err
}
