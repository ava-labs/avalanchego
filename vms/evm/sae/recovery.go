// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"sync/atomic"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/ethdb"
	"github.com/ava-labs/libevm/params"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/utils/unwind"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/hook"
	"github.com/ava-labs/avalanchego/vms/evm/saedb"
	"github.com/ava-labs/avalanchego/vms/evm/saexec"

	saetypes "github.com/ava-labs/avalanchego/vms/evm/types"
)

type recovery struct {
	db          ethdb.Database
	xdb         saetypes.ExecutionResults
	chainConfig *params.ChainConfig
	snowCtx     *snow.Context
	hooks       hook.Points
	config      Config
}

func (rec *recovery) newCanonicalBlock(num uint64, parent *blocks.Block) (*blocks.Block, error) {
	ethB, err := canonicalBlock(rec.db, num)
	if err != nil {
		return nil, err
	}
	return blocks.New(ethB, parent, nil, rec.hooks, rec.snowCtx.Log)
}

var errGenesisStateUnavailable = errors.New("genesis has no available post-execution state")

// lastCommittedBlock returns the highest settled block whose post-execution
// state is available on disk. This is required because its post-execution state
// is the basis for the worst-case checks needed for block verifications.
func (rec *recovery) lastCommittedBlock() (_ *blocks.Block, retErr error) {
	cache := state.NewDatabaseWithConfig(rec.db, rec.config.DBConfig.TrieDBConfig(rec.snowCtx.ChainDataDir, rec.snowCtx.Log))
	defer func() {
		// Unlike elsewhere in this package, the trie database MUST be closed on
		// both the success and error paths; it is only used to probe for
		// available state and ownership is never transferred to the caller.
		retErr = errors.Join(retErr, cache.TrieDB().Close())
	}()

	lastSettledHash := rawdb.ReadFinalizedBlockHash(rec.db)
	if lastSettledHash == (common.Hash{}) {
		return nil, errors.New("no finalized block recorded")
	}
	lastSettledHeight := rawdb.ReadHeaderNumber(rec.db, lastSettledHash)
	if lastSettledHeight == nil {
		return nil, fmt.Errorf("no height for finalized block %s", lastSettledHash)
	}

	rec.snowCtx.Log.Info(
		"searching for state from last settled block",
		zap.Stringer("hash", lastSettledHash),
		zap.Uint64("height", *lastSettledHeight),
	)

	// Search for highest settled post-execution state
	// Invariant: The state is written to disk AFTER the block is written to
	// disk. Therefore, the state can only lag behind the block read.
	// Additionally, we assume any block has been written atomically, so
	// if the last settled height was found, the underlying block is present.
	// [NewVM] requires a settled block's state to be available, so the search
	// always finds one between the last settled block and genesis.
	//
	// There's no reasonable cap on how far back to search, since the distance
	// between the settler and settled block is unbounded, and node crashes
	// must be accounted for.
	for height := *lastSettledHeight; ; height-- {
		ethB, err := canonicalBlock(rec.db, height)
		if err != nil {
			return nil, err
		}

		b, err := blocks.RestoreSettledBlock(ethB, rec.hooks, rec.snowCtx.Log, rec.db, rec.xdb, rec.chainConfig)
		if err != nil {
			return nil, err
		}

		if _, err := state.New(b.PostExecutionStateRoot(), cache, nil); err == nil { // if NO error
			rec.snowCtx.Log.Info(
				"found most recently executed settled block with available post-execution state",
				zap.Stringer("hash", b.Hash()),
				zap.Uint64("height", height),
			)
			return b, nil
		}

		if height == 0 {
			return nil, errGenesisStateUnavailable
		}
	}
}

// reexecutesSnapshot returns whether executing the accepted blocks after
// lastCommitted reaches the state held by the persisted snapshot.
//
// The snapshot and the committed state advance independently. A crash, or a
// shutdown while settlement lags far behind execution, can therefore leave the
// snapshot at a later block. It is still correct for that block, so it only
// needs regenerating, which may take hours, if no such block is found.
func (rec *recovery) reexecutesSnapshot(lastCommitted *blocks.Block) bool {
	if rec.config.DBConfig.SnapshotCacheMiB == 0 {
		return false
	}
	snapshotRoot := rawdb.ReadSnapshotRoot(rec.db)
	if snapshotRoot == (common.Hash{}) || snapshotRoot == lastCommitted.PostExecutionStateRoot() {
		return false
	}
	lastAccepted := rawdb.ReadHeaderNumber(rec.db, rawdb.ReadHeadFastBlockHash(rec.db))
	if lastAccepted == nil {
		return false // no block after the genesis has been accepted
	}

	for height := lastCommitted.Height() + 1; height <= *lastAccepted; height++ {
		root, err := blocks.ReadPostExecutionStateRoot(rec.xdb, height)
		switch {
		case errors.Is(err, database.ErrNotFound):
			// Synchronous blocks never have results, and accepted blocks don't
			// until they are executed.
		case err != nil:
			// Nothing else in recovery needs these results, as execution
			// replaces them, so they MUST NOT stop the VM from starting.
			rec.snowCtx.Log.Warn("reading execution results to find snapshot",
				zap.Uint64("height", height),
				zap.Error(err),
			)
			return false
		case root == snapshotRoot:
			rec.snowCtx.Log.Info("keeping snapshot ahead of last committed state",
				zap.Stringer("snapshot_root", snapshotRoot),
				zap.Uint64("snapshot_height", height),
				zap.Uint64("last_committed_height", lastCommitted.Height()),
			)
			return true
		}
	}
	return false
}

// recoverExecutor returns an [saexec.Executor] that is ready to execute any
// child of the last-known accepted block, and a map of all consensus-critical
// blocks.
//
// The [saedb.Tracker] contained within the [saexec.Executor] MUST be closed
// after the executor.
func recoverExecutor(
	ctx context.Context,
	db ethdb.Database,
	xdb saetypes.ExecutionResults,
	lastSettled *atomic.Pointer[blocks.Block],
	chainConfig *params.ChainConfig,
	snowCtx *snow.Context,
	hooks hook.Points,
	cfg Config,
	reg prometheus.Registerer,
) (
	_ *saexec.Executor,
	_ *syncMap[common.Hash, *blocks.Block],
	retErr error,
) {
	var closers unwind.Closers
	defer closers.CloseIfPointsToNonNil(&retErr)

	rec := &recovery{db, xdb, chainConfig, snowCtx, hooks, cfg}

	lastCommitted, err := rec.lastCommittedBlock()
	if err != nil {
		return nil, nil, fmt.Errorf("finding last committed state: %w", err)
	}
	lastCommittedRoot := lastCommitted.PostExecutionStateRoot()

	var trackerOpts []saedb.TrackerOption
	if rec.reexecutesSnapshot(lastCommitted) {
		trackerOpts = append(trackerOpts, saedb.WithSnapshotAhead())
	}
	tracker, err := saedb.NewTracker(
		rec.db,
		rec.config.DBConfig,
		lastCommittedRoot,
		rec.snowCtx.ChainDataDir,
		rec.snowCtx.Log,
		trackerOpts...,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("saedb.NewTracker(...): %w", err)
	}
	closers.Push(unwind.CloserFuncT(tracker.Close, lastCommittedRoot))

	consensusCritical := newSyncMap[common.Hash, *blocks.Block](
		func(b *blocks.Block) {
			// A synchronous block settles its own post-execution root, which
			// the [saexec.Executor] already tracks. The root MAY not exist yet,
			// making a track here a noop, but the untrack below would still
			// release a reference.
			if !b.Synchronous() {
				tracker.Track(b.SettledStateRoot())
			}
			// The post-execution root is tracked by the [saexec.Executor]
			// as soon as it's known. In the case of database recovery,
			// this occurred in [recovery.executeAllAccepted].
		},
		func(b *blocks.Block) {
			if !b.Synchronous() {
				tracker.Untrack(b.SettledStateRoot())
			}
			if b.Executed() { // i.e. deleted due to settlement not rejection
				tracker.Untrack(b.PostExecutionStateRoot())
			}
		},
	)

	exec, err := saexec.New(
		lastCommitted,
		lastSettled,
		headerSource(consensusCritical, rec.db),
		rec.chainConfig,
		rec.db,
		rec.xdb,
		tracker,
		rec.hooks,
		rec.snowCtx.Log,
		reg,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("saexec.New(...): %v", err)
	}
	closers.Push(exec)

	if err := rec.executeAllAccepted(ctx, exec); err != nil {
		return nil, nil, fmt.Errorf("executing all previously accepted blocks: %w", err)
	}
	if err := rec.populateConsensusCriticalBlocks(exec, consensusCritical); err != nil {
		return nil, nil, fmt.Errorf("finding consensus-critical blocks: %w", err)
	}
	return exec, consensusCritical, nil
}

func (rec *recovery) canonicalAfter(parent *blocks.Block) iter.Seq2[*blocks.Block, error] {
	return func(yield func(*blocks.Block, error) bool) {
		lastAcceptedHash := rawdb.ReadHeadFastBlockHash(rec.db)
		rec.snowCtx.Log.Info(
			"finding canonical blocks",
			zap.Stringer("parent_hash", parent.Hash()),
			zap.Uint64("parent_height", parent.Height()),
			zap.Stringer("last_accepted_hash", lastAcceptedHash),
		)

		if lastAcceptedHash == (common.Hash{}) {
			// SAE writes this hash on [VM.AcceptBlock], so no block after the
			// genesis has been accepted.
			return
		}

		for curr := parent; curr.Hash() != lastAcceptedHash; {
			b, err := rec.newCanonicalBlock(curr.Height()+1, curr)
			if !yield(b, err) || err != nil {
				return
			}
			curr = b
		}
	}
}

func (rec *recovery) executeAllAccepted(ctx context.Context, exec *saexec.Executor) error {
	var (
		after    = exec.LastExecuted()
		last     = after
		executed []*blocks.Block
	)
	for b, err := range rec.canonicalAfter(after) {
		if err != nil {
			return err
		}
		if err := exec.Enqueue(ctx, b); err != nil {
			return err
		}
		executed = append(executed, b)
		last = b
	}
	// The [saexec.Executor] settles a synchronous block after executing it, so
	// waiting for execution alone would race with that settlement.
	wait := last.WaitUntilExecuted
	if last.Synchronous() {
		wait = last.WaitUntilSettled
	}
	if err := wait(ctx); err != nil {
		return err
	}

	rec.snowCtx.Log.Info(
		"executed all accepted blocks",
		zap.Uint64("previously_executed_height", after.Height()),
		zap.Uint64("last_accepted_height", last.Height()),
	)

	// Consensus only requires post-execution state after and including the
	// last-settled block.
	keepFrom := hook.SettledHeight(rec.hooks, last.Header())
	for _, b := range executed {
		if b.NumberU64() < keepFrom {
			exec.Tracker.Untrack(b.PostExecutionStateRoot())
		}
	}
	return nil
}

// lastOf returns the lastOf element in a slice, which MUST NOT be empty.
func lastOf[E any](s []E) E {
	return s[len(s)-1]
}

// populateConsensusCriticalBlocks populates bMap with all blocks from the last
// executed back to, and including, the block that it settled. bMap MUST be
// empty and MUST already have its callbacks bound to the executor's state
// tracker.
func (rec *recovery) populateConsensusCriticalBlocks(exec *saexec.Executor, bMap *syncMap[common.Hash, *blocks.Block]) error {
	chain := []*blocks.Block{exec.LastExecuted()} // reverse height order

	// extend appends to the chain all the blocks in settler's ancestry up to
	// and including the block that it settled.
	extend := func(settler *blocks.Block) error {
		end := hook.SettledHeight(rec.hooks, settler.Header())
		for b := lastOf(chain); b.Height() > end; b = lastOf(chain) {
			parent, err := rec.newCanonicalBlock(b.Height()-1, nil)
			if err != nil {
				return err
			}
			chain = append(chain, parent)
		}
		return nil
	}

	if err := extend(exec.LastExecuted()); err != nil {
		return err
	}
	var (
		critical    = slices.Clone(chain)
		lastSettled = lastOf(chain)
		unsettled   = chain[:len(chain)-1]
	)

	// [recovery.executeAllAccepted] discarded the blocks we've just rebuilt,
	// but execution artefacts are required for determining worst-case state.
	for _, b := range critical[1:] { // [0] is [saexec.Executor.LastExecuted]
		if err := b.RestoreExecutionArtefacts(rec.db, rec.xdb, rec.chainConfig); err != nil {
			return err
		}
	}

	for i, b := range unsettled {
		if err := extend(b); err != nil {
			return err
		}
		if err := b.SetAncestors(chain[i+1], lastOf(chain)); err != nil {
			return err
		}
	}

	var (
		settled   = chain[len(unsettled):]
		blackhole = new(atomic.Pointer[blocks.Block])
	)
	for _, b := range settled {
		if b.Settled() { // e.g. genesis
			continue
		}
		if err := b.MarkSettled(blackhole); err != nil {
			return err
		}
	}

	for _, b := range critical {
		bMap.Store(b.Hash(), b)

		stage := blocks.Executed
		if b.Hash() == lastSettled.Hash() {
			stage = blocks.Settled
		}
		if err := b.CheckInvariants(stage); err != nil {
			return err
		}
	}
	return nil
}
