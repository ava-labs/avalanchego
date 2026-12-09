// SPDX-License-Identifier: BUSL-1.1
// Copyright (C) 2026, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package l1s implements the Subnet-EVM compatible L1 VM atop [sae.VM].
package l1s

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ava-labs/firewood-go/ffi"
	"go.uber.org/zap"

	// TODO(alarso16): Remove the dependency on the global module registration.
	_ "github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/registry" // register precompiles

	"github.com/ava-labs/avalanchego/database/prefixdb"
	"github.com/ava-labs/avalanchego/graft/evm/uptimetracker"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/version"
	"github.com/ava-labs/avalanchego/vms/evm/adaptor"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
	"github.com/ava-labs/avalanchego/vms/evm/imp/blockdelay"
	"github.com/ava-labs/avalanchego/vms/evm/imp/l1s/hookadaptor"
	"github.com/ava-labs/avalanchego/vms/evm/network"
	"github.com/ava-labs/avalanchego/vms/evm/sae"
	"github.com/ava-labs/avalanchego/vms/evm/sae/rpc"
	"github.com/ava-labs/avalanchego/vms/evm/types"

	avadb "github.com/ava-labs/avalanchego/database"
	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
)

var _ adaptor.ChainVM[*blocks.Block] = (*VM)(nil)

// VM wraps an [sae.VM] with the pieces specific to L1s.
type VM struct {
	*sae.VM          // created by [VM.Initialize]
	*network.Network // created by [VM.Initialize]

	// now is the clock provided to the [sae.VM] and is used for block building.
	now   func() time.Time
	pacer *blockdelay.Pacer // created by [VM.Initialize]

	log    logging.Logger               // set by [VM.Initialize]
	uptime *uptimetracker.UptimeTracker // created by [VM.Initialize]
}

var (
	ethDBPrefix        = []byte("ethdb")
	validatorsDBPrefix = []byte("validators")
)

// Initialize initializes the VM.
func (vm *VM) Initialize(
	ctx context.Context,
	snowCtx *snow.Context,
	avaDB avadb.Database,
	genesisBytes []byte,
	upgradeBytes []byte,
	configBytes []byte,
	_ []*snowcommon.Fx,
	appSender snowcommon.AppSender,
) error {
	userConfig, err := parseConfig(snowCtx, configBytes)
	if err != nil {
		return fmt.Errorf("parsing user config: %w", err)
	}
	genesis, err := parseGenesis(snowCtx, genesisBytes, upgradeBytes)
	if err != nil {
		return fmt.Errorf("parsing genesis: %w", err)
	}
	snowCtx.Log.Info("initializing L1",
		zap.Stringer("chainID", genesis.Config.ChainID),
		zap.Reflect("config", userConfig),
	)

	// When run as a plugin, the rpcchainvm wraps the provided database, so
	// [prefixdb.New] and [prefixdb.NewNested] are equivalent. Using
	// [prefixdb.NewNested] keeps the database format unchanged if this VM is
	// ever run in-process, where [prefixdb.New] would compress the prefixes.
	ethDB := types.NewEthDB(prefixdb.NewNested(ethDBPrefix, avaDB))
	if err := genesis.verifyAndWriteBlock(ethDB); err != nil {
		return fmt.Errorf("writing genesis block: %w", err)
	}

	saeConfig := userConfig.SAEConfig(vm.now)
	tdbConfig := saeConfig.DBConfig.TrieDBConfig(snowCtx.ChainDataDir, snowCtx.Log)
	if err := genesis.setupTrieDB(ethDB, tdbConfig); err != nil {
		return fmt.Errorf("setting up genesis trie: %w", err)
	}

	vm.Network, err = network.New(snowCtx, appSender, userConfig.NetworkOptions()...)
	if err != nil {
		return fmt.Errorf("creating network: %w", err)
	}

	vm.uptime, err = uptimetracker.New(snowCtx.ValidatorState, snowCtx.SubnetID, prefixdb.NewNested(validatorsDBPrefix, avaDB), unixClock(vm.now))
	if err != nil {
		return fmt.Errorf("creating uptime tracker: %w", err)
	}
	vm.log = snowCtx.Log
	saeConfig.RPCConfig.Extensions = []rpc.Extension{{
		API:       apiValidator,
		Namespace: validatorNamespace,
		Receiver:  &validatorService{uptime: vm.uptime},
	}}

	if err := snowCtx.Metrics.Register(firewood.Scheme, ffi.Gatherer{}); err != nil {
		return fmt.Errorf("registering firewood metrics: %w", err)
	}

	// TODO: Support state sync, which requires the [sae.VM] to be created
	// after the node has finished state syncing.
	hooks := newHooks(snowCtx, genesis.Config, vm.now, userConfig.DesiredDelayExponent())
	vm.VM, err = sae.NewVM(ctx, hookadaptor.Convert(hooks), saeConfig, snowCtx, genesis.Config, ethDB, vm.Network)
	if err != nil {
		return fmt.Errorf("creating SAE VM: %w", err)
	}
	vm.pacer = blockdelay.NewPacer(vm.now, vm.VM)
	return nil
}

// Connected notifies the uptime tracker and the embedded [network.Network].
func (vm *VM) Connected(ctx context.Context, nodeID ids.NodeID, ver *version.Application) error {
	if err := vm.uptime.Connect(nodeID); err != nil {
		return err
	}
	return vm.Network.Connected(ctx, nodeID, ver)
}

// Disconnected notifies the uptime tracker and the embedded [network.Network].
func (vm *VM) Disconnected(ctx context.Context, nodeID ids.NodeID) error {
	if err := vm.uptime.Disconnect(nodeID); err != nil {
		return err
	}
	return vm.Network.Disconnected(ctx, nodeID)
}

// uptimeSyncPeriod is the period between syncs of [VM.uptime] with the
// validator set.
const uptimeSyncPeriod = time.Minute

// SetState sets the state of the VM. If the state is transitioning to
// [snow.NormalOp], the uptime tracker starts syncing with the validator set.
// Any error returned is fatal.
func (vm *VM) SetState(ctx context.Context, state snow.State) error {
	if err := vm.VM.SetState(ctx, state); err != nil {
		return fmt.Errorf("setting sae.VM state: %w", err)
	}
	if state == snow.NormalOp {
		if err := vm.uptime.Start(ctx, uptimeSyncPeriod, vm.log); err != nil {
			return fmt.Errorf("starting uptime tracker: %w", err)
		}
	}
	return nil
}

// unixClock is a time source for [uptimetracker.New].
type unixClock func() time.Time

// UnixTime returns the current time, truncated to the second.
func (c unixClock) UnixTime() time.Time { return c().Truncate(time.Second) }

// WaitForEvent waits until the ACP-226 minimum block delay since the preferred
// block has elapsed, then waits for the SAE VM to produce an event.
func (vm *VM) WaitForEvent(ctx context.Context) (snowcommon.Message, error) {
	return vm.pacer.WaitForEvent(ctx, earliestBuildTime(vm.VM.GetPreference()))
}

// earliestBuildTime returns the earliest wall-clock time at which a child of b
// may be built.
func earliestBuildTime(b *blocks.Block) time.Time {
	h := b.Header()
	return blockTime(h).Add(delayExponent(h).DelayDuration())
}

// Shutdown gracefully closes the VM.
func (vm *VM) Shutdown(ctx context.Context) error {
	var errs []error
	if vm.uptime != nil {
		if err := vm.uptime.Shutdown(); err != nil {
			errs = append(errs, fmt.Errorf("shutting down uptime tracker: %w", err))
		}
	}
	if vm.VM != nil {
		errs = append(errs, vm.VM.Shutdown(ctx))
	}
	return errors.Join(errs...)
}
