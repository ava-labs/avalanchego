// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package txblocklist

import (
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/ava-labs/libevm/common"

	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/contract"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/precompileconfig"
)

var (
	_ precompileconfig.Config = (*Config)(nil)

	ErrCannotActivateBeforeDurango = errors.New("tx block list cannot be activated before Durango")
	ErrDuplicateAddress            = errors.New("duplicate address in tx block list config")
)

// Config implements the [precompileconfig.Config] interface and specifies the
// initial roles of the tx block list.
type Config struct {
	precompileconfig.Upgrade
	AdminAddresses   []common.Address `json:"adminAddresses,omitempty"`
	ManagerAddresses []common.Address `json:"managerAddresses,omitempty"`
	BlockedAddresses []common.Address `json:"blockedAddresses,omitempty"`
}

// NewConfig returns a config for a network upgrade at blockTimestamp that
// enables the tx block list with the given initial roles.
func NewConfig(blockTimestamp *uint64, admins []common.Address, blocked []common.Address, managers []common.Address) *Config {
	return &Config{
		Upgrade:          precompileconfig.Upgrade{BlockTimestamp: blockTimestamp},
		AdminAddresses:   admins,
		ManagerAddresses: managers,
		BlockedAddresses: blocked,
	}
}

// NewDisableConfig returns a config for a network upgrade at blockTimestamp
// that disables the tx block list.
func NewDisableConfig(blockTimestamp *uint64) *Config {
	return &Config{
		Upgrade: precompileconfig.Upgrade{
			BlockTimestamp: blockTimestamp,
			Disable:        true,
		},
	}
}

func (*Config) Key() string { return ConfigKey }

// Equal returns true if cfg is a [*Config] with the same upgrade and the same
// addresses in the same order.
func (c *Config) Equal(cfg precompileconfig.Config) bool {
	other, ok := cfg.(*Config)
	if !ok {
		return false
	}
	return c.Upgrade.Equal(&other.Upgrade) &&
		slices.Equal(c.AdminAddresses, other.AdminAddresses) &&
		slices.Equal(c.ManagerAddresses, other.ManagerAddresses) &&
		slices.Equal(c.BlockedAddresses, other.BlockedAddresses)
}

// Verify returns an error if the tx block list activates before Durango or if
// an address is listed more than once.
func (c *Config) Verify(chainConfig precompileconfig.ChainConfig) error {
	if timestamp := c.Timestamp(); timestamp != nil && !chainConfig.IsDurango(*timestamp) {
		return ErrCannotActivateBeforeDurango
	}

	seen := make(map[common.Address]Role)
	for role, addresses := range c.roles() {
		for _, address := range addresses {
			if previous, ok := seen[address]; ok {
				return fmt.Errorf("%w: %s as %s and %s", ErrDuplicateAddress, address, previous, role)
			}
			seen[address] = role
		}
	}
	return nil
}

func (c *Config) configure(state contract.StateDB) {
	for role, addresses := range c.roles() {
		for _, address := range addresses {
			setRole(state, address, role)
		}
	}
}

// roles yields the addresses of each initial role in a fixed order.
func (c *Config) roles() iter.Seq2[Role, []common.Address] {
	return func(yield func(Role, []common.Address) bool) {
		_ = yield(AdminRole, c.AdminAddresses) &&
			yield(ManagerRole, c.ManagerAddresses) &&
			yield(BlockedRole, c.BlockedAddresses)
	}
}
