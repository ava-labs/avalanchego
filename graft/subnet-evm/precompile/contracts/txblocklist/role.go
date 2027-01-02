// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package txblocklist

import (
	"math/big"

	"github.com/ava-labs/libevm/common"

	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contract"
)

// Role is the status of an address on the tx block list. The values are part of
// the state and MUST NOT change.
type Role uint64

const (
	NoRole      Role = iota // can send transactions
	BlockedRole             // cannot send transactions
	AdminRole               // can set the role of every other address
	ManagerRole             // can block and unblock addresses that have no other role
)

// GetRole returns the role of address on the tx block list.
func GetRole(state contract.StateReader, address common.Address) Role {
	return Role(state.GetState(ContractAddress, roleKey(address)).Big().Uint64())
}

// IsBlocked returns true if address cannot send transactions.
func IsBlocked(state contract.StateReader, address common.Address) bool {
	return GetRole(state, address) == BlockedRole
}

func setRole(state contract.StateDB, address common.Address, role Role) {
	state.SetState(ContractAddress, roleKey(address), common.BigToHash(role.Big()))
}

func roleKey(address common.Address) common.Hash {
	return common.BytesToHash(address.Bytes())
}

// Big returns the ABI representation of r.
func (r Role) Big() *big.Int {
	return new(big.Int).SetUint64(uint64(r))
}

func (r Role) String() string {
	switch r {
	case NoRole:
		return "NoRole"
	case BlockedRole:
		return "BlockedRole"
	case AdminRole:
		return "AdminRole"
	case ManagerRole:
		return "ManagerRole"
	default:
		return "UnknownRole"
	}
}

// canChange returns true if an address with role r can change the role of
// another address.
func (r Role) canChange(from, to Role) bool {
	switch r {
	case AdminRole:
		return true
	case ManagerRole:
		return (from == NoRole || from == BlockedRole) && (to == NoRole || to == BlockedRole)
	default:
		return false
	}
}
