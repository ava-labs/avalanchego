// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package syncvm

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/vms/evm/adaptor"
	"github.com/ava-labs/avalanchego/vms/evm/statesync"

	enginecommon "github.com/ava-labs/avalanchego/snow/engine/common"
)

var (
	_ Syncer[*statesync.Summary] = (*statesync.Syncer)(nil)
	// Paired with a type serving summaries, the [Acceptor] is a full
	// [adaptor.SyncableVM].
	_ adaptor.SyncableVM[*statesync.Summary] = (*struct {
		*Acceptor[*statesync.Summary]
		*statesync.Handler
	})(nil)
)

var _ adaptor.SummaryProperties = fakeSummary{}

type fakeSummary struct{}

func (fakeSummary) Bytes() []byte {
	return nil
}

func (fakeSummary) Height() uint64 {
	return 0
}

func (fakeSummary) ID() ids.ID {
	return ids.Empty
}

type callType int

const (
	callShouldAcceptSummary callType = iota + 1
	callSync
	callWriteSynced
)

var _ Syncer[fakeSummary] = (*fakeSyncer)(nil)

// fakeSyncer is a [Syncer] with configurable results that records the order
// in which its methods are called.
type fakeSyncer struct {
	stateSyncDisabled bool
	rejectSummary     bool
	sync              func(context.Context) error // nil is a no-op
	writeErr          error

	calls []callType
}

func (f *fakeSyncer) StateSyncEnabled() bool {
	return !f.stateSyncDisabled
}

func (f *fakeSyncer) ShouldAcceptSummary(fakeSummary) bool {
	f.calls = append(f.calls, callShouldAcceptSummary)
	return !f.rejectSummary
}

func (f *fakeSyncer) Sync(ctx context.Context, _ fakeSummary) error {
	f.calls = append(f.calls, callSync)
	if f.sync == nil {
		return nil
	}
	return f.sync(ctx)
}

func (f *fakeSyncer) WriteSynced(fakeSummary) error {
	f.calls = append(f.calls, callWriteSynced)
	return f.writeErr
}

// TestAcceptorStateSyncEnabled checks that the syncer is asked for its config.
func TestAcceptorStateSyncEnabled(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			f := &fakeSyncer{stateSyncDisabled: !enabled}
			a := NewAcceptor(f)
			got, err := a.StateSyncEnabled(t.Context())
			require.NoErrorf(t, err, "%T.StateSyncEnabled()", a)
			require.Equalf(t, enabled, got, "%T.StateSyncEnabled()", a)
		})
	}
}

// TestAcceptorGetOngoingSyncStateSummary checks that state sync is not
// resumable.
func TestAcceptorGetOngoingSyncStateSummary(t *testing.T) {
	a := NewAcceptor(&fakeSyncer{})
	_, err := a.GetOngoingSyncStateSummary(t.Context())
	require.ErrorIsf(t, err, database.ErrNotFound, "%T.GetOngoingSyncStateSummary()", a)
}

// TestAcceptorAcceptSummary checks that an accepted summary is synced in the
// background, with any error from [Syncer.Sync] or [Syncer.WriteSynced]
// reported by [Acceptor.SyncError] once [Acceptor.WaitForEvent] returns.
func TestAcceptorAcceptSummary(t *testing.T) {
	var (
		errSync  = errors.New("sync failed")
		errWrite = errors.New("write failed")
	)

	tests := []struct {
		name      string
		syncer    *fakeSyncer
		wantErr   error
		wantCalls []callType
	}{
		{
			name:      "success",
			syncer:    &fakeSyncer{},
			wantCalls: []callType{callShouldAcceptSummary, callSync, callWriteSynced},
		},
		{
			name: "sync_error",
			syncer: &fakeSyncer{
				sync: func(context.Context) error { return errSync },
			},
			wantErr:   errSync,
			wantCalls: []callType{callShouldAcceptSummary, callSync},
		},
		{
			name:      "write_error",
			syncer:    &fakeSyncer{writeErr: errWrite},
			wantErr:   errWrite,
			wantCalls: []callType{callShouldAcceptSummary, callSync, callWriteSynced},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := NewAcceptor(tt.syncer)

			mode, err := a.AcceptSummary(t.Context(), fakeSummary{})
			require.NoErrorf(t, err, "%T.AcceptSummary()", a)
			require.Equalf(t, block.StateSyncStatic, mode, "%T.AcceptSummary()", a)

			msg, err := a.WaitForEvent(t.Context())
			requireSyncDone(t, waitForEventResult{msg, err})
			require.ErrorIsf(t, a.SyncError(), tt.wantErr, "%T.SyncError()", a)
			require.Equal(t, tt.wantCalls, tt.syncer.calls, "order of Syncer calls")
			require.NoErrorf(t, a.Shutdown(t.Context()), "%T.Shutdown() after sync", a)
		})
	}
}

type waitForEventResult struct {
	msg enginecommon.Message
	err error
}

// waitForEventAsync calls [Acceptor.WaitForEvent] in a new goroutine, sending
// its result on the returned channel.
func waitForEventAsync(ctx context.Context, a *Acceptor[fakeSummary]) <-chan waitForEventResult {
	ch := make(chan waitForEventResult, 1)
	go func() {
		msg, err := a.WaitForEvent(ctx)
		ch <- waitForEventResult{msg: msg, err: err}
	}()
	return ch
}

// requireBlocked waits for all goroutines in the synctest bubble to be durably
// blocked, then asserts that nothing has been sent on ch.
func requireBlocked[T any](t *testing.T, ch <-chan T, msg string) {
	t.Helper()
	synctest.Wait()
	require.Empty(t, ch, msg)
}

// requireSyncDone asserts that [Acceptor.WaitForEvent] returned a
// StateSyncDone message.
func requireSyncDone(t *testing.T, r waitForEventResult) {
	t.Helper()
	require.NoError(t, r.err, "WaitForEvent()")
	require.Equal(t, enginecommon.StateSyncDone, r.msg, "WaitForEvent()")
}

// TestAcceptorWaitForEventWithoutSync checks that, if no sync is ever
// started, [Acceptor.WaitForEvent] never reports StateSyncDone and instead
// blocks until its context is canceled.
func TestAcceptorWaitForEventWithoutSync(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T, *Acceptor[fakeSummary])
	}{
		{
			name:  "no_summary",
			setup: func(*testing.T, *Acceptor[fakeSummary]) {},
		},
		{
			name: "summary_skipped",
			setup: func(t *testing.T, a *Acceptor[fakeSummary]) {
				mode, err := a.AcceptSummary(t.Context(), fakeSummary{})
				require.NoErrorf(t, err, "%T.AcceptSummary()", a)
				require.Equalf(t, block.StateSyncSkipped, mode, "%T.AcceptSummary()", a)
			},
		},
		{
			name: "shutdown",
			setup: func(t *testing.T, a *Acceptor[fakeSummary]) {
				require.NoErrorf(t, a.Shutdown(t.Context()), "%T.Shutdown()", a)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := NewAcceptor(&fakeSyncer{rejectSummary: true})
				tt.setup(t, a)

				ctx, cancel := context.WithCancel(t.Context())
				resultCh := waitForEventAsync(ctx, a)
				requireBlocked(t, resultCh, "WaitForEvent() returned before context canceled")

				cancel()
				result := <-resultCh
				require.ErrorIsf(t, result.err, context.Canceled, "%T.WaitForEvent() without sync", a)
				require.Zerof(t, result.msg, "%T.WaitForEvent() without sync", a)
			})
		})
	}
}

// TestAcceptorIgnoresCallerCancellation checks that canceling the context
// passed to [Acceptor.AcceptSummary], which callers may idiomatically do once
// it returns, does not cancel the sync.
func TestAcceptorIgnoresCallerCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := &fakeSyncer{
			sync: func(ctx context.Context) error {
				<-release
				// Had the caller's cancellation reached the sync, it would
				// surface here, and then in SyncError.
				return ctx.Err()
			},
		}
		a := NewAcceptor(f)

		ctx, cancel := context.WithCancel(t.Context())
		mode, err := a.AcceptSummary(ctx, fakeSummary{})
		require.NoErrorf(t, err, "%T.AcceptSummary()", a)
		require.Equalf(t, block.StateSyncStatic, mode, "%T.AcceptSummary()", a)
		cancel()

		resultCh := waitForEventAsync(t.Context(), a)
		requireBlocked(t, resultCh, "WaitForEvent() returned before sync finished")
		close(release)

		requireSyncDone(t, <-resultCh)
		require.NoErrorf(t, a.SyncError(), "%T.SyncError() after caller canceled", a)
	})
}

// TestAcceptorSkipped checks that a summary rejected by the [Syncer] is not
// synced.
func TestAcceptorSkipped(t *testing.T) {
	f := &fakeSyncer{rejectSummary: true}
	a := NewAcceptor(f)

	mode, err := a.AcceptSummary(t.Context(), fakeSummary{})
	require.NoErrorf(t, err, "%T.AcceptSummary()", a)
	require.Equalf(t, block.StateSyncSkipped, mode, "%T.AcceptSummary()", a)
	require.Equal(t, []callType{callShouldAcceptSummary}, f.calls, "Syncer calls")
	require.NoErrorf(t, a.Shutdown(t.Context()), "%T.Shutdown() without sync", a)
}

// TestAcceptorShutdownCancelsMidSync checks that [Acceptor.Shutdown] cancels
// an ongoing sync and waits for it to exit.
func TestAcceptorShutdownCancelsMidSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSyncer{sync: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}}
		a := NewAcceptor(f)

		mode, err := a.AcceptSummary(t.Context(), fakeSummary{})
		require.NoErrorf(t, err, "%T.AcceptSummary()", a)
		require.Equalf(t, block.StateSyncStatic, mode, "%T.AcceptSummary()", a)

		resultCh := waitForEventAsync(t.Context(), a)
		requireBlocked(t, resultCh, "WaitForEvent() returned before shutdown")

		require.NoErrorf(t, a.Shutdown(t.Context()), "%T.Shutdown()", a)

		requireSyncDone(t, <-resultCh)
		require.ErrorIsf(t, a.SyncError(), context.Canceled, "%T.SyncError()", a)
	})
}

// TestAcceptorShutdownTimeout checks that [Acceptor.Shutdown] returns its
// context's error if the sync doesn't exit in time, and that the sync still
// runs to completion afterwards.
func TestAcceptorShutdownTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := &fakeSyncer{
			// Deliberately ignores cancellation, acting as a Syncer that is
			// slow to respond to Shutdown.
			sync: func(ctx context.Context) error {
				<-release
				return ctx.Err()
			},
		}
		a := NewAcceptor(f)

		mode, err := a.AcceptSummary(t.Context(), fakeSummary{})
		require.NoErrorf(t, err, "%T.AcceptSummary()", a)
		require.Equalf(t, block.StateSyncStatic, mode, "%T.AcceptSummary()", a)

		resultCh := waitForEventAsync(t.Context(), a)
		requireBlocked(t, resultCh, "WaitForEvent() returned before shutdown")

		ctx, cancel := context.WithCancel(t.Context())
		shutdownCh := make(chan error, 1)
		go func() {
			shutdownCh <- a.Shutdown(ctx)
		}()
		requireBlocked(t, shutdownCh, "Shutdown() returned before its context was canceled")

		cancel()
		require.ErrorIsf(t, <-shutdownCh, context.Canceled, "%T.Shutdown() with canceled context", a)
		requireBlocked(t, resultCh, "WaitForEvent() returned before sync finished")

		close(release)
		requireSyncDone(t, <-resultCh)
		require.ErrorIsf(t, a.SyncError(), context.Canceled, "%T.SyncError()", a)
	})
}
