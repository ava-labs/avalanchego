// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package vmtest

import (
	"maps"
	"math/big"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/types"

	"github.com/ava-labs/avalanchego/vms/evm/imp/vmconfig"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"
)

// SharedConfig holds the SUT options common to every VM. A VM's own SUT config
// embeds it, which makes that config a [SUTConfig].
type SharedConfig struct {
	Genesis core.Genesis
	// Clock is the VM's clock. [SUT.WaitForPendingTxs] advances it past the
	// ACP-226 minimum block delay; see [Config.Clock].
	Clock            *saetest.Clock
	SkipRPCTransport bool
	// VMConfig is the shared part of the config that the VM is initialized
	// with.
	VMConfig vmconfig.Config
}

// Shared returns c.
func (c *SharedConfig) Shared() *SharedConfig { return c }

// A SUTConfig is a VM's SUT config.
type SUTConfig interface {
	Shared() *SharedConfig
}

// A SUTOption configures a [SUTConfig].
type SUTOption func(SUTConfig)

// WithVMConfig applies fn to [SharedConfig.VMConfig].
func WithVMConfig(fn func(*vmconfig.Config)) SUTOption {
	return func(c SUTConfig) {
		fn(&c.Shared().VMConfig)
	}
}

// WithMaxAllocFor configures the SUT's genesis to allocate the maximum possible
// balance to each address, leaving the rest of the genesis allocation intact.
func WithMaxAllocFor(addrs ...common.Address) SUTOption {
	return func(c SUTConfig) {
		maps.Copy(c.Shared().Genesis.Alloc, saetest.MaxAllocFor(addrs...))
	}
}

// WithAccount adds an account to the SUT's genesis, leaving the rest of the
// genesis allocation intact.
func WithAccount(addr common.Address, acc types.Account) SUTOption {
	if acc.Balance == nil {
		acc.Balance = big.NewInt(0)
	}
	return func(c SUTConfig) {
		c.Shared().Genesis.Alloc[addr] = acc
	}
}

// WithVMTime sets the clock used by the VM and returns it so that tests can
// control it. The option MAY be passed to multiple SUTs so that they share the
// clock.
func WithVMTime(startTime time.Time) (SUTOption, *saetest.Clock) {
	clock := saetest.NewClock(startTime, time.Millisecond)
	opt := func(c SUTConfig) {
		c.Shared().Clock = clock
	}
	return opt, clock
}

// WithoutRPCTransport skips the SUT's real HTTP/WebSocket transport. Required
// under testing/synctest, where real sockets never reach a durable block.
//
// The resulting SUT has no RPC surface: [SUT.EthClient] is left nil, so tests
// using this option must drive the VM directly (e.g. via the txpool and
// consensus methods) rather than through RPC.
//
// TODO: investigate in-process client implementations (e.g. served over
// net.Pipe or an in-memory listener) that stay durably blocked under
// synctest, so RPC-driven tests can run in a bubble too.
func WithoutRPCTransport() SUTOption {
	return func(c SUTConfig) {
		c.Shared().SkipRPCTransport = true
	}
}

// WithMinDelayTarget sets the ACP-226 minimum block delay (ms) the VM votes
// for; nil is no vote.
func WithMinDelayTarget(ms *uint64) SUTOption {
	return WithVMConfig(func(c *vmconfig.Config) {
		c.MinDelayTarget = ms
	})
}
