// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package saedb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ava-labs/firewood-go/ffi"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/state/snapshot"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/ethdb"
	"github.com/ava-labs/libevm/triedb"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/graft/evm/customrawdb"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"

	graftsnap "github.com/ava-labs/avalanchego/graft/evm/core/state/snapshot"
)

var (
	// ErrFirewoodNotEmpty is returned by [PrepareDB] if both HashDB and
	// Firewood state are present, so it is ambiguous which to keep.
	ErrFirewoodNotEmpty = errors.New("both HashDB and Firewood state found; delete one of them (or re-sync)")
	// ErrMigratedToFirewood is returned by [PrepareDB] if the hash scheme is
	// configured after the HashDB state has started being deleted.
	ErrMigratedToFirewood = errors.New("state has been migrated from HashDB to Firewood; set the firewood scheme")

	errMigratedRootMismatch = errors.New("migrated Firewood root does not match HashDB root")
)

// migrationPhase is persisted under [firewoodMigrationKey] to make the
// HashDB-to-Firewood migration resumable after a crash.
type migrationPhase byte

const (
	migrationNotStarted migrationPhase = iota
	// migrationCopying is written before any state is written to Firewood.
	// The Firewood database MAY contain a partial copy and is safe to wipe.
	migrationCopying
	// migrationCopied is written once Firewood contains the complete state
	// and has been persisted. HashDB state MAY be partially deleted.
	migrationCopied
	// migrationDone is written once all HashDB state has been deleted.
	migrationDone
)

var firewoodMigrationKey = []byte("SAEFirewoodMigration")

func readMigrationPhase(db ethdb.KeyValueReader) (migrationPhase, error) {
	has, err := db.Has(firewoodMigrationKey)
	if err != nil || !has {
		return migrationNotStarted, err
	}
	v, err := db.Get(firewoodMigrationKey)
	if err != nil {
		return migrationNotStarted, err
	}
	if len(v) != 1 || migrationPhase(v[0]) > migrationDone {
		return migrationNotStarted, fmt.Errorf("invalid Firewood migration marker %#x", v)
	}
	return migrationPhase(v[0]), nil
}

func writeMigrationPhase(db ethdb.KeyValueWriter, p migrationPhase) error {
	return db.Put(firewoodMigrationKey, []byte{byte(p)})
}

var (
	// migrationBatchOps is the number of Firewood operations written per
	// commit while copying. Only modified in tests.
	migrationBatchOps = 100_000
	// hashDBDeleteBatch is the number of HashDB trie nodes deleted per batch.
	// Only modified in tests.
	hashDBDeleteBatch = 10_000
)

const migrationLogInterval = 30 * time.Second

// migration converts HashDB state into Firewood state.
type migration struct {
	db               ethdb.Database
	hashDB, firewood Config
	dataDir          string
	log              logging.Logger
}

// migrate copies the HashDB state at root into an empty Firewood database,
// and then deletes the HashDB state.
func (m *migration) migrate(ctx context.Context, phase migrationPhase, root common.Hash) error {
	m.log.Info("migrating HashDB state to Firewood", zap.Stringer("root", root))
	if err := m.resetFirewood(phase); err != nil {
		return err
	}
	if err := writeMigrationPhase(m.db, migrationCopying); err != nil {
		return err
	}
	if err := m.copyHashDBToFirewood(ctx, root); err != nil {
		return err
	}
	if err := writeMigrationPhase(m.db, migrationCopied); err != nil {
		return err
	}
	return m.deleteHashDBState(ctx)
}

// genesisRoot returns the state root of the canonical genesis block.
func genesisRoot(db ethdb.Reader) (common.Hash, error) {
	hash := rawdb.ReadCanonicalHash(db, 0)
	header := rawdb.ReadHeader(db, hash, 0)
	if header == nil {
		return common.Hash{}, errors.New("no canonical genesis header")
	}
	return header.Root, nil
}

// hashDBStatePresent reports whether the database contains HashDB state, as
// evidenced by a snapshot root or a legacy trie node for the genesis root.
func hashDBStatePresent(db ethdb.Database) (bool, error) {
	if rawdb.ReadSnapshotRoot(db) != (common.Hash{}) {
		return true, nil
	}
	root, err := genesisRoot(db)
	if err != nil {
		return false, err
	}
	return rawdb.HasLegacyTrieNode(db, root), nil
}

func (m *migration) firewoodDir() string {
	return filepath.Join(m.dataDir, FirewoodDirectory)
}

// resetFirewood deletes the Firewood database so the copy starts from an empty
// state. A Firewood database is only deleted if it is empty or holds a partial
// copy from an interrupted migration.
func (m *migration) resetFirewood(phase migrationPhase) error {
	if phase != migrationCopying {
		empty, err := m.isFirewoodEmpty()
		if err != nil {
			return err
		}
		if !empty {
			return ErrFirewoodNotEmpty
		}
	}
	return os.RemoveAll(m.firewoodDir())
}

// isFirewoodEmpty reports whether the Firewood database holds no state.
func (m *migration) isFirewoodEmpty() (bool, error) {
	fw, err := m.openFirewood()
	if err != nil {
		return false, err
	}
	root := common.Hash(fw.Firewood.Root())
	if err := fw.Close(); err != nil {
		return false, err
	}
	return root == types.EmptyRootHash, nil
}

func (m *migration) openFirewood() (*firewood.TrieDB, error) {
	tdb := triedb.NewDatabase(m.db, m.firewood.TrieDBConfig(m.dataDir, m.log))
	fw, ok := tdb.Backend().(*firewood.TrieDB)
	if !ok {
		return nil, errors.Join(
			fmt.Errorf("expected Firewood backend, got %T", tdb.Backend()),
			tdb.Close(),
		)
	}
	return fw, nil
}

// copyHashDBToFirewood writes all accounts and storage of the HashDB state at
// root into the (empty) Firewood database, via the snapshot, and verifies the
// resulting Firewood root.
func (m *migration) copyHashDBToFirewood(ctx context.Context, root common.Hash) (retErr error) {
	hashCfg := m.hashDB
	hashTDB := triedb.NewDatabase(m.db, hashCfg.TrieDBConfig(m.dataDir, m.log))
	defer func() {
		retErr = errors.Join(retErr, hashTDB.Close())
	}()

	m.log.Info("loading snapshot for Firewood migration; this may regenerate it", zap.Stringer("root", root))
	cacheMiB := hashCfg.SnapshotCacheMiB
	if cacheMiB == 0 { // snapshot disabled during normal operation
		cacheMiB = DefaultSnapshotCacheSizeMiB
	}
	// A synchronous build (the default) blocks until any regeneration is done.
	snaps, err := snapshot.New(snapshot.Config{CacheSize: int(cacheMiB)}, m.db, hashTDB, root) // #nosec G115 -- checked in [Config.Verify]
	if err != nil {
		return fmt.Errorf("snapshot.New(..., %s): %w", root, err)
	}
	defer snaps.Release()

	fw, err := m.openFirewood()
	if err != nil {
		return err
	}
	if err := copySnapshot(ctx, snaps, root, fw.Firewood, m.log); err != nil {
		return errors.Join(err, fw.Close())
	}
	if err := fw.Close(); err != nil {
		return fmt.Errorf("closing Firewood: %w", err)
	}

	// Reopening guarantees that the state was persisted before any HashDB
	// state is deleted.
	fw, err = m.openFirewood()
	if err != nil {
		return err
	}
	got := common.Hash(fw.Firewood.Root())
	if err := fw.Close(); err != nil {
		return err
	}
	if got != root {
		return fmt.Errorf("%w: got %s; want %s", errMigratedRootMismatch, got, root)
	}
	m.log.Info("copied HashDB state to Firewood", zap.Stringer("root", root))
	return nil
}

type firewoodUpdater interface {
	Update([]ffi.BatchOp) (ffi.Hash, error)
}

// copySnapshot writes every account and storage slot in the snapshot at root
// to fw, in batches of [migrationBatchOps]. Keys and values are identical to
// those written by the [firewood.TrieDB].
func copySnapshot(ctx context.Context, snaps *snapshot.Tree, root common.Hash, fw firewoodUpdater, log logging.Logger) error {
	var (
		batch           = make([]ffi.BatchOp, 0, migrationBatchOps)
		accounts, slots uint64
		start, lastLog  = time.Now(), time.Now()
		lastAccount     common.Hash
		flush           = func() error {
			if len(batch) == 0 {
				return nil
			}
			if _, err := fw.Update(batch); err != nil {
				return fmt.Errorf("writing Firewood batch: %w", err)
			}
			batch = make([]ffi.BatchOp, 0, migrationBatchOps)
			if time.Since(lastLog) > migrationLogInterval {
				lastLog = time.Now()
				log.Info("migrating HashDB state to Firewood",
					zap.Uint64("accounts", accounts),
					zap.Uint64("slots", slots),
					zap.Stringer("last_account", lastAccount),
					zap.Duration("elapsed", time.Since(start)),
				)
			}
			return nil
		}
		add = func(op ffi.BatchOp) error {
			batch = append(batch, op)
			if len(batch) < migrationBatchOps {
				return nil
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return flush()
		}
	)

	accIt, err := snaps.AccountIterator(root, common.Hash{})
	if err != nil {
		return fmt.Errorf("snapshot account iterator: %w", err)
	}
	defer accIt.Release()

	for accIt.Next() {
		accHash := accIt.Hash()
		lastAccount = accHash
		full, err := types.FullAccount(accIt.Account())
		if err != nil {
			return fmt.Errorf("decoding snapshot account %s: %w", accHash, err)
		}
		fullRLP, err := types.FullAccountRLP(accIt.Account())
		if err != nil {
			return fmt.Errorf("encoding account %s: %w", accHash, err)
		}
		if err := add(ffi.Put(accHash.Bytes(), fullRLP)); err != nil {
			return err
		}
		accounts++

		if full.Root == types.EmptyRootHash {
			continue
		}
		if err := copyStorage(snaps, root, accHash, add, &slots); err != nil {
			return err
		}
	}
	if err := accIt.Error(); err != nil {
		return fmt.Errorf("iterating snapshot accounts: %w", err)
	}
	if err := flush(); err != nil {
		return err
	}
	log.Info("finished writing HashDB state to Firewood",
		zap.Uint64("accounts", accounts),
		zap.Uint64("slots", slots),
		zap.Duration("elapsed", time.Since(start)),
	)
	return nil
}

func copyStorage(snaps *snapshot.Tree, root, accHash common.Hash, add func(ffi.BatchOp) error, slots *uint64) error {
	it, err := snaps.StorageIterator(root, accHash, common.Hash{})
	if err != nil {
		return fmt.Errorf("snapshot storage iterator for %s: %w", accHash, err)
	}
	defer it.Release()

	for it.Next() {
		key := make([]byte, 0, 2*common.HashLength)
		key = append(key, accHash.Bytes()...)
		key = append(key, it.Hash().Bytes()...)
		// The snapshot stores the RLP-encoded slot, as does Firewood.
		if err := add(ffi.Put(key, common.CopyBytes(it.Slot()))); err != nil {
			return err
		}
		*slots++
	}
	if err := it.Error(); err != nil {
		return fmt.Errorf("iterating snapshot storage of %s: %w", accHash, err)
	}
	return nil
}

// deleteHashDBState deletes the snapshot and all HashDB trie nodes, then
// marks the migration as done. It is idempotent.
func (m *migration) deleteHashDBState(ctx context.Context) error {
	m.log.Info("deleting HashDB snapshot")
	if err := graftsnap.WipeSnapshotSync(ctx, m.db); err != nil {
		return fmt.Errorf("wiping snapshot: %w", err)
	}
	batch := m.db.NewBatch()
	rawdb.DeleteSnapshotJournal(batch)
	rawdb.DeleteSnapshotRecoveryNumber(batch)
	rawdb.DeleteSnapshotDisabled(batch)
	if err := customrawdb.DeleteSnapshotBlockHash(batch); err != nil {
		return err
	}
	if err := batch.Write(); err != nil {
		return err
	}

	m.log.Info("deleting HashDB trie nodes")
	n, err := deleteLegacyTrieNodes(ctx, m.db)
	if err != nil {
		return fmt.Errorf("deleting HashDB trie nodes: %w", err)
	}
	m.log.Info("deleted HashDB state", zap.Uint64("trie_nodes", n))
	return writeMigrationPhase(m.db, migrationDone)
}

// deleteLegacyTrieNodes deletes every key of length [common.HashLength], which
// in the hash scheme are exactly the trie nodes.
func deleteLegacyTrieNodes(ctx context.Context, db ethdb.KeyValueStore) (uint64, error) {
	var (
		batch   = db.NewBatch()
		pending int
		deleted uint64
		it      = db.NewIterator(nil, nil)
	)
	defer func() { it.Release() }()

	for it.Next() {
		key := it.Key()
		if len(key) != common.HashLength {
			continue
		}
		if err := batch.Delete(key); err != nil {
			return deleted, err
		}
		pending++
		if pending < hashDBDeleteBatch {
			continue
		}
		if err := ctx.Err(); err != nil {
			return deleted, err
		}

		// A new iterator is necessary to actually delete the keys
		seek := common.CopyBytes(key)
		it.Release()
		if err := batch.Write(); err != nil {
			return deleted, err
		}
		deleted += uint64(pending)
		pending = 0
		batch.Reset()
		it = db.NewIterator(nil, seek)
	}
	if err := it.Error(); err != nil {
		return deleted, err
	}
	if err := batch.Write(); err != nil {
		return deleted, err
	}
	return deleted + uint64(pending), nil
}
