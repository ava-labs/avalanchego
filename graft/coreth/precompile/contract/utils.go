// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package contract

import (
	"strings"

	"github.com/ava-labs/libevm/accounts/abi"
	"github.com/ava-labs/libevm/core/vm"
)

// WriteGasCostPerSlot is the gas cost for a stateful precompile to write one
// storage slot.
const WriteGasCostPerSlot = 20_000

// DeductGas tries to consume requiredGas, and if not possible, consumes all
// available and returns [vm.ErrOutOfGas].
func DeductGas(env vm.PrecompileEnvironment, requiredGas uint64) error {
	if env.UseGas(requiredGas) {
		return nil
	}
	env.UseGas(env.Gas())
	return vm.ErrOutOfGas
}

// ParseABI parses the given ABI string and returns the parsed ABI.
// If the ABI is invalid, it panics.
func ParseABI(rawABI string) abi.ABI {
	parsed, err := abi.JSON(strings.NewReader(rawABI))
	if err != nil {
		panic(err)
	}

	return parsed
}
