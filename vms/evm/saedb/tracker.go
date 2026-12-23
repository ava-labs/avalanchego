// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package saedb

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/state/snapshot"
	"github.com/ava-labs/libevm/ethdb"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/ava-labs/libevm/triedb"
	"github.com/ava-labs/libevm/triedb/hashdb"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/graft/evm/customrawdb"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
)

const (
	// FirewoodDirectory is the subdirectory to data directory provided in
	// [Config.TrieDBConfig] where the Firewood database will be stored.
	FirewoodDirectory = "firewood"

	// DefaultCommitInterval is the recommended number of blocks between commits
	// of the state trie to disk.
	DefaultCommitInterval = 4096

	// DefaultTrieCacheSizeMiB is the recommended cache size for the
	// [triedb.Database] used by a [Tracker].
	DefaultTrieCacheSizeMiB = 512

	// DefaultSnapshotCacheSizeMiB is the recommended snapshot cache size used
	// by a [Tracker].
	DefaultSnapshotCacheSizeMiB = 256

	mibToBytes = 1024 * 1024

	// maxCacheMiB is the largest MiB value that can be converted to bytes
	// without overflowing an int.
	maxCacheMiB = math.MaxInt / mibToBytes
)

// Used in [Tracker.maybeCap] to determine memory pressure.
const (
	defaultMaxCap           = 512 * mibToBytes
	defaultTargetCommitSize = 20 * mibToBytes

	// defaultTargetCommitSize >= ethdb.IdealBatchSize
	_ uint = defaultTargetCommitSize - ethdb.IdealBatchSize
)

// Config allows parameterization of the TrieDB and when state is committed.
//
// TODO(alarso16): completely separate HashDB and Firewood options.
type Config struct {
	Scheme            string // trie database scheme to use; defaults to [rawdb.HashScheme]
	TrieCacheMiB      uint64 // size of the TrieDB cache
	SnapshotCacheMiB  uint64 // size of the snapshot cache - if 0, snapshots are disabled
	Archival          bool   // if true, state will be persisted regularly for RPC support
	CommitInterval    uint64 // MUST be set to a non-zero value
	AllowMissingTries bool   // allow switching from archival to pruning on a DB that ran archival
	StateHistory      uint64 // Number of recent states to guarantee. Minimum of [core.TriesInMemory].

	// only configurable for tests
	maxCapBytes       common.StorageSize
	targetCommitBytes common.StorageSize
}

var (
	errZeroCommitInterval = errors.New("commit interval must be non-zero")
	errCacheTooLarge      = fmt.Errorf("cache size exceeds maximum of %d MiB", maxCacheMiB)
	errUnknownScheme      = errors.New("unknown trie database scheme")
)

func (c Config) Verify() error {
	if c.CommitInterval == 0 {
		return errZeroCommitInterval
	}
	if c.TrieCacheMiB > maxCacheMiB {
		return fmt.Errorf("%w: TrieCacheMiB (%d)", errCacheTooLarge, c.TrieCacheMiB)
	}
	if c.SnapshotCacheMiB > maxCacheMiB {
		return fmt.Errorf("%w: SnapshotCacheMiB (%d)", errCacheTooLarge, c.SnapshotCacheMiB)
	}
	switch c.Scheme {
	case "", firewood.Scheme, rawdb.HashScheme:
	default:
		return fmt.Errorf("%w: %q", errUnknownScheme, c.Scheme)
	}

	return nil
}

// TrieDBConfig returns a config that can be used to create a [triedb.Database]
// based on the [Config] parameters provided. All arguments MUST be provided.
//
// All [triedb.Database] MUST be closed.
func (c Config) TrieDBConfig(dataDir string, log logging.Logger) *triedb.Config {
	switch c.Scheme {
	case firewood.Scheme:
		if c.TrieCacheMiB == 0 {
			// Firewood doesn't allow memory-only operation
			c.TrieCacheMiB = DefaultTrieCacheSizeMiB
		}
		return &triedb.Config{
			DBOverride: firewood.Config{
				Path:                   filepath.Join(dataDir, FirewoodDirectory),
				CacheSizeBytes:         uint(c.TrieCacheMiB) * mibToBytes,
				StateHistory:           c.stateHistory(),
				DeferredCommitInterval: c.CommitInterval,
				Archive:                c.Archival,
				Log:                    log,
			}.BackendConstructor,
		}
	case rawdb.HashScheme, "":
		return &triedb.Config{
			HashDB: &hashdb.Config{
				CleanCacheSize: int(c.TrieCacheMiB) * mibToBytes, // #nosec G115 -- checked in [Config.Verify]
			},
		}
	default:
		log.Error("defaulting to hashdb",
			zap.Error(errUnknownScheme),
			zap.String("scheme", c.Scheme),
		)
		return nil
	}
}

// stateHistory returns the number of recent states to retain in memory. This
// MUST be >= [core.TriesInMemory], because snapshot generation resumes at the
// root of its disk layer, which is never more than [core.TriesInMemory] blocks
// behind.
func (c Config) stateHistory() uint64 {
	return max(core.TriesInMemory, c.StateHistory)
}

func (c Config) snapConfig() *snapshot.Config {
	if c.SnapshotCacheMiB <= 0 {
		return nil
	}
	if c.Scheme == firewood.Scheme {
		// Firewood already has efficient value lookups, so the snapshot
		// provides unnecessary overhead.
		return nil
	}
	return &snapshot.Config{
		CacheSize:  int(c.SnapshotCacheMiB), //#nosec G115 -- checked in [Config.Verify]
		AsyncBuild: true,
	}
}

func (c Config) maxCap() common.StorageSize {
	if c.maxCapBytes > 0 {
		return c.maxCapBytes
	}
	return defaultMaxCap
}

func (c Config) targetCommitSize() common.StorageSize {
	if c.targetCommitBytes > 0 {
		return c.targetCommitBytes
	}
	return defaultTargetCommitSize
}

var _ StateDBOpener = (*Tracker)(nil)

// Tracker provides an abstraction to state-related operations, managing all
// database operations not exposed by the [state.StateDB] itself.
//
// All methods are safe to be called even after [Tracker.Close], but state
// will be unavailable.
type Tracker struct {
	snaps *snapshot.Tree
	cache state.Database

	// recent is a ring of the post-execution roots of the most recently
	// executed blocks, each holding a reference that keeps its trie in memory
	// for the snapshot generator. Of length returned by [Config.stateHistory].
	recent     []common.Hash
	recentNext int

	config Config
	log    logging.Logger
}

type trackerConfig struct {
	snapshotAhead bool
}

// TrackerOption configures [NewTracker].
type TrackerOption = options.Option[trackerConfig]

// WithSnapshotAhead keeps the persisted snapshot even though its root isn't the
// last-executed one. Without this option, such a snapshot is regenerated.
//
// It MUST only be used if execution is known to reach the snapshot's root.
// Until then, all state is read from the trie.
func WithSnapshotAhead() TrackerOption {
	return options.Func[trackerConfig](func(c *trackerConfig) {
		c.snapshotAhead = true
	})
}

// NewTracker provides a new [Tracker] on the underlying database.
func NewTracker(db ethdb.Database, c Config, lastExecuted common.Hash, dataDir string, log logging.Logger, opts ...TrackerOption) (*Tracker, error) {
	if err := c.Verify(); err != nil {
		return nil, err
	}
	if err := protectTrieIndex(db, c); err != nil {
		return nil, fmt.Errorf("preventing missing tries: %w", err)
	}

	cache := state.NewDatabaseWithConfig(db, c.TrieDBConfig(dataDir, log))
	var snaps *snapshot.Tree
	if snapConf := c.snapConfig(); snapConf != nil {
		snapConf.Recovery = options.As(opts...).snapshotAhead

		var err error
		// This may log a warning if the VM did not shutdown gracefully, and
		// start background generation.
		snaps, err = snapshot.New(*snapConf, db, cache.TrieDB(), lastExecuted)
		if err != nil {
			return nil, err
		}
	}
	return &Tracker{
		snaps:  snaps,
		cache:  cache,
		config: c,
		log:    log,
		recent: make([]common.Hash, c.stateHistory()),
	}, nil
}

// TrieDB returns the trie database used by [Tracker.StateDB].
func (t *Tracker) TrieDB() *triedb.Database {
	return t.cache.TrieDB()
}

// Snapshot returns any snapshot that is used by a [state.StateDB] returned
// by [Tracker.StateDB]. This MAY be nil.
func (t *Tracker) Snapshot() *snapshot.Tree {
	return t.snaps
}

// CommitInterval returns the number of blocks between guaranteed commits of the
// settled state, as configured in [Config.CommitInterval].
func (t *Tracker) CommitInterval() uint64 {
	return t.config.CommitInterval
}

// Track tracks the root and may commit the trie associated with the root
// to the database if [Config.ShouldCommitTrieDB] returns true, or the [Config]
// specifies that the node is archival.
//
// This state will be available in memory until [Tracker.Untrack] has been
// called for the root as many times as [Tracker.Track] has been called.
func (t *Tracker) Track(root common.Hash) {
	// Never returns an error because it is a [triedb.HashDB].
	if err := t.cache.TrieDB().Reference(root, common.Hash{}); err != nil {
		t.log.Error("*triedb.Database.Reference()", zap.Error(err))
	}
}

// BlockExecuted informs the Tracker that the block at height executed to
// executionRoot, settling the state at settledRoot. It MAY call
// [triedb.Database.Commit], based on the following priorities:
//
// 1. If [Config.Scheme] is [firewood.Scheme], the settled root is committed.
// 2. If [Config.Archival] is true, then `executionRoot` will be committed.
// 3. If [ShouldCommitTrieDB] based on `height`, `settledRoot` is committed.
// 4. If there is sufficient memory pressure in HashDB, flushes the oldest trie nodes to disk.
// 5. Otherwise, nothing is committed.
//
// While the snapshot is enabled, the Tracker also holds its own reference to
// the executed state, as if by [Tracker.Track], and releases it once
// [core.TriesInMemory] later blocks have executed.
func (t *Tracker) BlockExecuted(settledRoot, executionRoot common.Hash, height uint64) error {
	t.retain(executionRoot)

	var (
		commit  common.Hash
		because string
	)
	switch {
	case t.config.Scheme == firewood.Scheme:
		// Firewood prunes all but the last state on disk after shutdown.
		// Persisting the execution root would make VM recovery (re-execution
		// since last settled) impossible, as Firewood can only build off the
		// most recent state.
		commit = settledRoot
		because = "settled"
	case t.config.Archival:
		commit = executionRoot
		because = "post-execution archive"
	case ShouldCommitTrieDB(height, t.config.CommitInterval):
		commit = settledRoot
		because = "settled"
	default:
		if err := t.maybeCap(height); err != nil {
			return fmt.Errorf("triedb.Database.Cap() at block %d: %v", height, err)
		}
		return nil
	}

	tdb := t.cache.TrieDB()
	if err := tdb.Commit(commit, false /* log */); err != nil {
		return fmt.Errorf("%T.Commit(%#x) %s at end of block %d: %v", tdb, commit, because, height, err)
	}
	return nil
}

// retain holds a reference to `root` until [Config.stateHistory] later roots
// have been retained.
func (t *Tracker) retain(root common.Hash) {
	t.Track(root)
	if toEvict := t.recent[t.recentNext]; toEvict != (common.Hash{}) {
		t.Untrack(toEvict)
	}
	t.recent[t.recentNext] = root
	t.recentNext++
	t.recentNext %= len(t.recent)
}

// maybeCap checks if the in-memory state of a HashDB is too high for an efficient
// [triedb.Database.Commit] and, if so, moves the oldest state to disk.
func (t *Tracker) maybeCap(height uint64) error {
	var (
		maxCap           = t.config.maxCap()
		targetCommitSize = t.config.targetCommitSize() // for [triedb.Database.Commit]
		commitInterval   = t.config.CommitInterval
	)

	// The cap shrinks linearly as we approach the commit interval
	distanceFromCommit := commitInterval - height%commitInterval
	slope := (maxCap - targetCommitSize) / common.StorageSize(commitInterval)
	targetCap := common.StorageSize(distanceFromCommit)*slope + targetCommitSize

	tdb := t.cache.TrieDB()
	_, inMemory, _ := tdb.Size()
	if inMemory <= targetCap {
		return nil
	}

	return tdb.Cap(targetCap - ethdb.IdealBatchSize) // avoid small DB writes
}

// Untrack informs the [Tracker] that the state corresponding
// with `root` can have its reference count reduced. If the reference
// count is 0, the state will be removed from memory.
//
// This should be called on each block after its state is no longer
// needed. If the state is already on disk, no operation is performed.
func (t *Tracker) Untrack(root common.Hash) {
	// Never returns an error because it is a [triedb.HashDB].
	if err := t.cache.TrieDB().Dereference(root); err != nil {
		t.log.Error("*triedb.Database.Dereference()", zap.Error(err))
	}
}

// StateDB provides a [state.StateDB] at the given root.
//
// Each [state.StateDB] can be constructed and used concurrently.
// However, the right to call [state.StateDB.Commit] is reserved
// for canonical blocks, as any other use could result in a memory
// leak or state corruption.
func (t *Tracker) StateDB(root common.Hash) (*state.StateDB, error) {
	return state.New(root, t.cache, t.snaps)
}

// Close commits the state at root to disk, flattens any snapshot onto it, and
// releases all resources associated with the [triedb.Database]. root SHOULD be
// the state that a subsequent [NewTracker] opens at, otherwise the snapshot is
// regenerated instead of loaded.
//
// The snapshot is left as is if its layer at root was already flattened away,
// which happens when settlement lags execution by more than the number of
// retained diff layers. Only 8 are retained while the snapshot is generating.
// A subsequent [NewTracker] then needs [WithSnapshotAhead] to load it.
func (t *Tracker) Close(root common.Hash) error {
	var errs []error

	tdb := t.cache.TrieDB()
	if err := tdb.Commit(root, false /* log */); err != nil {
		errs = append(errs, fmt.Errorf("%T.Commit(%#x): %v", tdb, root, err))
	}

	if t.snaps != nil {
		// We don't use [snapshot.Tree.Journal] because re-orgs are impossible under
		// SAE so we don't mind flattening all snapshot layers to disk. Note that
		// calling `Cap([disk root], 0)` returns an error when it's actually a
		// no-op, so we ensure there are changes.
		switch diskRoot := t.snaps.DiskRoot(); {
		case root == diskRoot:
		case t.snaps.Snapshot(root) == nil:
			t.log.Info("snapshot is ahead of the state being closed",
				zap.Stringer("snapshot_root", diskRoot),
				zap.Stringer("root", root),
			)
		default:
			if err := t.snaps.Cap(root, 0); err != nil {
				errs = append(errs, fmt.Errorf("%T.Cap(%#x, 0): %v", t.snaps, root, err))
			}
		}

		// Cancel any background snapshot builds.
		// MUST be done before closing the TrieDB, otherwise the background
		// builds will race with the close.
		t.snaps.Release()
	}

	if err := tdb.Close(); err != nil {
		errs = append(errs, fmt.Errorf("%T.Close(): %v", tdb, err))
	}

	return errors.Join(errs...)
}

var errRefuseToCorruptArchiver = errors.New(`node is switching from non-pruning to pruning; if this is intentional, set "allow-missing-tries" via config, otherwise disable pruning`)

// protectTrieIndex prevents a pruning run from deleting tries stored by a
// previous archival run. Archival runs persistently mark the database, and
// the marker is never removed. Pruning runs against a marked database return
// [errRefuseToCorruptArchiver] unless [Config.AllowMissingTries] is set,
// which bypasses the check without removing the marker.
func protectTrieIndex(db ethdb.KeyValueStore, c Config) error {
	if c.Archival {
		return customrawdb.WritePruningDisabled(db)
	}
	prevArchival, err := customrawdb.HasPruningDisabled(db)
	if err != nil {
		return err
	}
	if prevArchival && !c.AllowMissingTries {
		return errRefuseToCorruptArchiver
	}
	return nil
}
