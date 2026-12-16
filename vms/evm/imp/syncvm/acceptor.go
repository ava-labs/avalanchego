// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package syncvm provides the lifecycle management of a state sync, agnostic
// to how summaries are served or synced to.
package syncvm

import (
	"context"
	"sync"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils"
	"github.com/ava-labs/avalanchego/vms/evm/adaptor"
)

// A Syncer can fully state-sync to a summary. Each method MUST only be called
// once, in the following order:
//   - [Syncer.StateSyncEnabled]
//   - [Syncer.ShouldAcceptSummary]
//   - [Syncer.Sync]
//   - [Syncer.WriteSynced]
type Syncer[SP adaptor.SummaryProperties] interface {
	// StateSyncEnabled checks whether the node should query for state summaries.
	StateSyncEnabled() bool
	// ShouldAcceptSummary returns true if the summary should be state synced
	// to, given the current disk state.
	ShouldAcceptSummary(SP) bool
	// Sync fetches all state required by the summary. It MUST return promptly
	// once the context is canceled. Any error returned is treated as fatal.
	Sync(context.Context, SP) error
	// WriteSynced finalizes the state sync, such that the VM can start from
	// the summary. It is only called after a successful Sync.
	WriteSynced(SP) error
}

// Acceptor syncs to accepted summaries in the background with a [Syncer],
// whose lifecycle it manages. It provides every method of
// [adaptor.SyncableVM] other than those serving and parsing summaries.
//
// It MUST be constructed with [NewAcceptor].
type Acceptor[SP adaptor.SummaryProperties] struct {
	syncer Syncer[SP]

	// Lifecycle management
	mu      sync.Mutex
	stopped bool
	cancel  context.CancelFunc
	err     utils.Atomic[error]
	done    chan struct{}
}

// NewAcceptor returns an [Acceptor] that syncs with `syncer`.
func NewAcceptor[SP adaptor.SummaryProperties](syncer Syncer[SP]) *Acceptor[SP] {
	return &Acceptor[SP]{
		syncer: syncer,
		done:   make(chan struct{}),
	}
}

// StateSyncEnabled checks whether the node should query for state summaries.
func (a *Acceptor[SP]) StateSyncEnabled(context.Context) (bool, error) {
	return a.syncer.StateSyncEnabled(), nil
}

// GetOngoingSyncStateSummary is not implemented. It always returns
// [database.ErrNotFound].
//
// TODO(alarso16): Allow resuming state sync.
func (*Acceptor[SP]) GetOngoingSyncStateSummary(context.Context) (SP, error) {
	var zero SP
	return zero, database.ErrNotFound
}

// HealthCheck returns the current health status of state syncing.
func (*Acceptor[SP]) HealthCheck(context.Context) (any, error) {
	return nil, nil
}

// WaitForEvent blocks until the entire state sync is complete.
func (a *Acceptor[SP]) WaitForEvent(ctx context.Context) (common.Message, error) {
	select {
	case <-a.done:
		return common.StateSyncDone, nil
	case <-ctx.Done():
		return 0, context.Cause(ctx)
	}
}

// SyncError returns any error that has occurred thusfar during state sync.
func (a *Acceptor[SP]) SyncError() error {
	return a.err.Get()
}

// AcceptSummary ensures the summary should be accepted. If it shouldn't, it
// returns [block.StateSyncSkipped]. Otherwise, it asynchronously begins the
// state sync, calling [Syncer.Sync] followed by [Syncer.WriteSynced].
// [Acceptor.WaitForEvent] will return [common.StateSyncDone] once the sync
// is complete. Any error from during the state sync can be read via
// [Acceptor.SyncError].
//
// AcceptSummary MUST only be called once.
func (a *Acceptor[SP]) AcceptSummary(ctx context.Context, summary SP) (block.StateSyncMode, error) {
	s := a.syncer
	if !s.ShouldAcceptSummary(summary) {
		return block.StateSyncSkipped, nil
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return block.StateSyncSkipped, nil
	}

	// The sync runs in a goroutine that outlives this call, but callers
	// idiomatically cancel ctx on return.
	ctx, a.cancel = context.WithCancel(context.WithoutCancel(ctx))
	go func() {
		defer a.cancel()
		defer close(a.done) // result barrier: a.err is now readable

		if err := s.Sync(ctx, summary); err != nil {
			a.err.Set(err)
			return
		}
		a.err.Set(s.WriteSynced(summary))
	}()
	return block.StateSyncStatic, nil
}

// Shutdown cancels any ongoing state sync and waits for the sync goroutine to
// exit, returning early with the context's error if ctx expires first. After
// Shutdown, no new sync can be started.
func (a *Acceptor[SP]) Shutdown(ctx context.Context) error {
	a.mu.Lock()
	a.stopped = true
	cancel := a.cancel
	a.mu.Unlock()

	if cancel == nil {
		// no sync was ever started
		return nil
	}
	cancel()
	select {
	case <-a.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
