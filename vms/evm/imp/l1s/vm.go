// SPDX-License-Identifier: BUSL-1.1
// Copyright (C) 2026, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package l1s implements the Subnet-EVM compatible L1 VM atop [sae.VM].
package l1s

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/ava-labs/firewood-go/ffi"
	"github.com/ava-labs/libevm/triedb"
	"go.uber.org/zap"

	// TODO(alarso16): Remove the dependency on the global module registration.
	_ "github.com/ava-labs/avalanchego/graft/subnet-evm/precompile/registry" // register precompiles

	"github.com/ava-labs/avalanchego/api"
	"github.com/ava-labs/avalanchego/database/prefixdb"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/utils"
	"github.com/ava-labs/avalanchego/vms/evm/adaptor"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
	"github.com/ava-labs/avalanchego/vms/evm/imp/blockdelay"
	"github.com/ava-labs/avalanchego/vms/evm/imp/l1s/hookadaptor"
	"github.com/ava-labs/avalanchego/vms/evm/imp/syncvm"
	"github.com/ava-labs/avalanchego/vms/evm/network"
	"github.com/ava-labs/avalanchego/vms/evm/sae"
	"github.com/ava-labs/avalanchego/vms/evm/statesync"
	"github.com/ava-labs/avalanchego/vms/evm/types"

	apimetrics "github.com/ava-labs/avalanchego/api/metrics"
	avadb "github.com/ava-labs/avalanchego/database"
	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
)

var (
	_ adaptor.ChainVM[*blocks.Block]         = (*VM)(nil)
	_ adaptor.SyncableVM[*statesync.Summary] = (*VM)(nil)
)

// VM wraps an [sae.VM] with the pieces specific to L1s.
type VM struct {
	*sae.VM                              // created by [VM.SetState] as bootstrapping or normal op
	*network.Network                     // created by [VM.Initialize]
	*statesync.Handler                   // created by [VM.Initialize]
	*syncvm.Acceptor[*statesync.Summary] // created by [VM.Initialize]

	// now is the clock provided to the [sae.VM] and is used for block building.
	now   func() time.Time
	pacer *blockdelay.Pacer // created by [VM.SetState] as bootstrapping or normal op

	mode                 utils.Atomic[snow.State]
	finishInitialize     func(context.Context) error
	finishInitializeOnce sync.Once
	handlers             *api.MutableHTTPHandlers

	closeMu sync.Mutex
	onClose []func(context.Context) error // called in reverse order on shutdown
	closed  bool
}

var (
	ethDBPrefix      = []byte("ethdb")
	errAlreadyClosed = errors.New("already closed")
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
) (retErr error) {
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, vm.Shutdown(ctx))
		}
	}()

	vm.closeMu.Lock() // [VM.Shutdown] acquires this lock.
	defer vm.closeMu.Unlock()
	if vm.closed {
		return errAlreadyClosed
	}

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

	reg, err := apimetrics.MakeAndRegister(snowCtx.Metrics, "l1s")
	if err != nil {
		return fmt.Errorf("making metrics: %w", err)
	}

	// When run as a plugin, the rpcchainvm wraps the provided database, so
	// [prefixdb.New] and [prefixdb.NewNested] are equivalent. Using
	// [prefixdb.NewNested] keeps the database format unchanged if this VM is
	// ever run in-process, where [prefixdb.New] would compress the prefixes.
	ethDB := types.NewEthDB(prefixdb.NewNested(ethDBPrefix, avaDB))
	if err := genesis.verifyAndWriteBlock(ethDB); err != nil {
		return fmt.Errorf("writing genesis block: %w", err)
	}

	saeConfig := userConfig.SAEConfig(vm.now)

	vm.Network, err = network.New(snowCtx, appSender, userConfig.NetworkOptions()...)
	if err != nil {
		return fmt.Errorf("creating network: %w", err)
	}

	if err := snowCtx.Metrics.Register(firewood.Scheme, ffi.Gatherer{}); err != nil {
		return fmt.Errorf("registering firewood metrics: %w", err)
	}

	hooks := hookadaptor.Convert(newHooks(snowCtx, genesis.Config, vm.now, userConfig.DesiredDelayExponent()))
	syncConfig := userConfig.stateSyncConfig(snowCtx.NetworkID)
	vm.Handler, err = statesync.New(syncConfig, ethDB, snowCtx, vm.Network, hooks)
	if err != nil {
		return fmt.Errorf("creating statesync handler: %w", err)
	}
	vm.Acceptor = syncvm.NewAcceptor(statesync.NewSyncer(syncConfig, hooks, snowCtx, vm.Network, ethDB))
	vm.onClose = append(vm.onClose, vm.Acceptor.Shutdown)

	vm.handlers = api.NewMutableHTTPHandlers(sae.HandlerPaths...)

	// [VM.finishInitialize] adds the [sae.VM] after all necessary state is available.
	// This MUST be called exactly once, guaranteed using [VM.finishInitializeOnce].
	vm.finishInitialize = func(ctx context.Context) error {
		vm.closeMu.Lock()
		defer vm.closeMu.Unlock()
		if vm.closed {
			return errAlreadyClosed
		}

		tdbConfig := saeConfig.DBConfig.TrieDBConfig(snowCtx.ChainDataDir, snowCtx.Log)
		if err := genesis.setupTrieDB(ethDB, tdbConfig); err != nil {
			return fmt.Errorf("setting up genesis trie: %w", err)
		}

		// Uses of [sae.VM] are NOT protected by [VM.closeMu]. However,
		// [VM.activeHandler] ensures that methods accessing [sae.VM] only occur
		// AFTER [vm.SetState] is called with [snow.Bootstrapping] or
		// [snow.NormalOp], which guarantees that this method has returned no error.
		var err error
		vm.VM, err = sae.NewVM(ctx, hooks, saeConfig, snowCtx, genesis.Config, ethDB, vm.Network)
		if err != nil {
			return fmt.Errorf("creating SAE VM: %w", err)
		}
		vm.onClose = append(vm.onClose, vm.VM.Shutdown)
		vm.pacer = blockdelay.NewPacer(vm.now, vm.VM)

		m, err := vm.VM.CreateHandlers(ctx)
		if err != nil {
			return fmt.Errorf("creating SAE handlers: %w", err)
		}
		vm.handlers.Set(m)

		// Register state sync server
		tdb, snaps := vm.VM.EVMState()
		// Firewood can only be opened once, but a HashDB shouldn't share a
		// cache with execution.
		if saeConfig.DBConfig.Scheme != firewood.Scheme {
			tdb = triedb.NewDatabase(ethDB, tdbConfig)
			vm.onClose = append(vm.onClose, func(context.Context) error {
				return tdb.Close()
			})
		}
		if err := statesync.RegisterHandlers(snowCtx.Log, vm.Network.Network, ethDB, tdb, snaps, reg); err != nil {
			return fmt.Errorf("registering state sync server: %w", err)
		}
		return nil
	}

	return nil
}

// CreateHandlers returns the HTTP handlers exposed by the underlying SAE VM.
// None of the handlers are usable until after the [VM] is set as
// bootstrapping/normal operation.
func (vm *VM) CreateHandlers(context.Context) (map[string]http.Handler, error) {
	return vm.handlers.AsInterface(), nil
}

// SetState sets the state of the VM. If the state is transitioning to
// [snow.Bootstrapping], the full VM will be initialized. Any error returned
// is fatal.
func (vm *VM) SetState(ctx context.Context, state snow.State) error {
	if state >= snow.Bootstrapping {
		var err error
		vm.finishInitializeOnce.Do(func() {
			if err = vm.Acceptor.SyncError(); err != nil {
				return
			}
			err = vm.finishInitialize(ctx)
		})
		if err != nil {
			return err
		}

		if err := vm.VM.SetState(ctx, state); err != nil {
			return fmt.Errorf("setting sae.VM state: %w", err)
		}
	}

	// MUST occur after [VM.finishInitialize] to avoid race setting [VM.VM].
	vm.mode.Set(state)
	return nil
}

var (
	_ stateDependent = (*sae.VM)(nil)
	_ stateDependent = (*statesync.Handler)(nil)
)

type stateDependent interface {
	ParseBlock(context.Context, []byte) (*blocks.Block, error)
	GetBlock(context.Context, ids.ID) (*blocks.Block, error)
	GetBlockIDAtHeight(context.Context, uint64) (ids.ID, error)
	LastAccepted(context.Context) (ids.ID, error)
}

func (vm *VM) activeHandler() stateDependent {
	if vm.mode.Get() >= snow.Bootstrapping {
		return vm.VM
	}
	return vm.Handler
}

// HealthCheck returns the current health status of the VM.
func (vm *VM) HealthCheck(ctx context.Context) (any, error) {
	if vm.mode.Get() >= snow.Bootstrapping {
		return vm.VM.HealthCheck(ctx)
	}
	return vm.Acceptor.HealthCheck(ctx)
}

// ParseBlock parses a block from bytes.
func (vm *VM) ParseBlock(ctx context.Context, blockBytes []byte) (*blocks.Block, error) {
	return vm.activeHandler().ParseBlock(ctx, blockBytes)
}

// GetBlock returns the [blocks.Block] with the given ID.
func (vm *VM) GetBlock(ctx context.Context, id ids.ID) (*blocks.Block, error) {
	return vm.activeHandler().GetBlock(ctx, id)
}

// GetBlockIDAtHeight returns the ID of the block at the given height.
func (vm *VM) GetBlockIDAtHeight(ctx context.Context, height uint64) (ids.ID, error) {
	return vm.activeHandler().GetBlockIDAtHeight(ctx, height)
}

// LastAccepted returns the ID of the last accepted block.
func (vm *VM) LastAccepted(ctx context.Context) (ids.ID, error) {
	return vm.activeHandler().LastAccepted(ctx)
}

// earliestBuildTime returns the earliest wall-clock time at which a child of b
// may be built.
func earliestBuildTime(b *blocks.Block) time.Time {
	h := b.Header()
	return blockTime(h).Add(delayExponent(h).DelayDuration())
}

// WaitForEvent waits for the state sync to complete if the VM is state syncing.
// Once bootstrapping, it waits until the ACP-226 minimum block delay since the
// preferred block has elapsed, then waits for the SAE VM to produce an event.
func (vm *VM) WaitForEvent(ctx context.Context) (snowcommon.Message, error) {
	switch vm.mode.Get() {
	case snow.Initializing:
		// no event can occur while the VM is initializing.
		<-ctx.Done()
		return 0, context.Cause(ctx)
	case snow.StateSyncing:
		return vm.Acceptor.WaitForEvent(ctx)
	}
	return vm.pacer.WaitForEvent(ctx, earliestBuildTime(vm.VM.GetPreference()))
}

// Shutdown releases every resource allocated by [VM.Initialize] in reverse
// order.
//
// It is idempotent and safe to call after a partially-failed [VM.Initialize].
func (vm *VM) Shutdown(ctx context.Context) error {
	vm.closeMu.Lock()
	defer vm.closeMu.Unlock()
	if vm.closed {
		return nil
	}
	vm.closed = true

	errs := make([]error, len(vm.onClose))
	for i, f := range slices.Backward(vm.onClose) {
		errs[i] = f(ctx)
	}
	vm.onClose = nil
	return errors.Join(errs...)
}
