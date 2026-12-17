// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package saedb

import (
	"bytes"
	"math/big"
	"path/filepath"
	"testing"

	"github.com/ava-labs/firewood-go/ffi"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/state/snapshot"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/crypto"
	"github.com/ava-labs/libevm/ethdb"
	"github.com/ava-labs/libevm/triedb"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/evm/customrawdb"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
)

// setMigrationBatchSizes MUST NOT be used by parallel tests.
func setMigrationBatchSizes(t *testing.T, ops, deletes int) {
	t.Helper()
	oldOps, oldDeletes := migrationBatchOps, hashDBDeleteBatch
	migrationBatchOps, hashDBDeleteBatch = ops, deletes
	t.Cleanup(func() {
		migrationBatchOps, hashDBDeleteBatch = oldOps, oldDeletes
	})
}

func hashConfig() Config {
	return Config{Scheme: rawdb.HashScheme, CommitInterval: 1}
}

func firewoodConfig() Config {
	return Config{Scheme: firewood.Scheme, CommitInterval: 1}
}

// writeHashDBState commits a state with numAccounts accounts, some with code
// and storage, to a HashDB and returns its root.
func writeHashDBState(t *testing.T, db ethdb.Database, numAccounts int) common.Hash {
	t.Helper()

	tdb := triedb.NewDatabase(db, hashConfig().TrieDBConfig(t.TempDir(), loggingtest.New(t, logging.Debug)))
	defer func() { require.NoError(t, tdb.Close(), "triedb.Close()") }()

	sdb, err := state.New(types.EmptyRootHash, state.NewDatabaseWithNodeDB(db, tdb), nil)
	require.NoError(t, err, "state.New()")
	for i := range numAccounts {
		addr := common.Address{byte(i), 0x01}
		sdb.SetBalance(addr, uint256.NewInt(uint64(i)+1))
		sdb.SetNonce(addr, uint64(i))
		if i%3 != 0 {
			continue
		}
		sdb.SetCode(addr, []byte{byte(i)})
		for j := range i%7 + 1 {
			sdb.SetState(addr, common.Hash{byte(j)}, common.Hash{byte(i), byte(j) + 1})
		}
	}
	root, err := sdb.Commit(0, true)
	require.NoError(t, err, "Commit()")
	require.NoError(t, tdb.Commit(root, false), "triedb.Commit()")
	return root
}

// writeHeaders writes a canonical chain whose header at height i has roots[i]
// as its (settled) state root, and marks the last as accepted if it isn't the
// genesis.
func writeHeaders(t *testing.T, db ethdb.Database, roots ...common.Hash) {
	t.Helper()
	parent := common.Hash{}
	for i, root := range roots {
		header := &types.Header{
			ParentHash: parent,
			Number:     big.NewInt(int64(i)),
			Root:       root,
			Difficulty: big.NewInt(0),
		}
		rawdb.WriteHeader(db, header)
		rawdb.WriteCanonicalHash(db, header.Hash(), uint64(i))
		parent = header.Hash()
	}
	if len(roots) > 1 {
		rawdb.WriteHeadFastBlockHash(db, parent)
	}
}

// writeHashDBChain writes a HashDB node's database: committed genesis state,
// a later committed settled state, and newer uncommitted settled roots. It
// returns the root expected to be migrated.
func writeHashDBChain(t *testing.T, db ethdb.Database) common.Hash {
	t.Helper()
	genesis := writeHashDBState(t, db, 32)
	committed := writeHashDBState(t, db, 64)
	writeHeaders(t, db, genesis, genesis, committed, common.Hash{0xde}, common.Hash{0xad})
	return committed
}

// writeGarbageFirewood writes a Firewood database with a non-empty root.
func writeGarbageFirewood(t *testing.T, dataDir string) {
	t.Helper()
	fw, err := firewood.New(firewood.DefaultConfig(filepath.Join(dataDir, FirewoodDirectory), loggingtest.New(t, logging.Debug)))
	require.NoError(t, err, "firewood.New()")
	_, err = fw.Firewood.Update([]ffi.BatchOp{ffi.Put(common.Hash{0xff}.Bytes(), []byte{0x01})})
	require.NoError(t, err, "Update()")
	require.NoError(t, fw.Close(), "Close()")
}

func firewoodRoot(t *testing.T, dataDir string) common.Hash {
	t.Helper()
	fw, err := firewood.New(firewood.DefaultConfig(filepath.Join(dataDir, FirewoodDirectory), loggingtest.New(t, logging.Debug)))
	require.NoError(t, err, "firewood.New()")
	root := common.Hash(fw.Firewood.Root())
	require.NoError(t, fw.Close(), "Close()")
	return root
}

func requirePhase(t *testing.T, db ethdb.Database, want migrationPhase) {
	t.Helper()
	got, err := readMigrationPhase(db)
	require.NoError(t, err, "readMigrationPhase()")
	require.Equal(t, want, got, "migration phase")
}

func requireHashDBStateDeleted(t *testing.T, db ethdb.Database) {
	t.Helper()

	requirePhase(t, db, migrationDone)
	require.Zero(t, rawdb.ReadSnapshotRoot(db), "rawdb.ReadSnapshotRoot()")

	it := db.NewIterator(nil, nil)
	defer it.Release()
	for it.Next() {
		key := it.Key()
		require.NotEqualf(t, common.HashLength, len(key), "HashDB trie node %#x remains", key)
		isSnapAccount := bytes.HasPrefix(key, rawdb.SnapshotAccountPrefix) && len(key) == len(rawdb.SnapshotAccountPrefix)+common.HashLength
		isSnapStorage := bytes.HasPrefix(key, rawdb.SnapshotStoragePrefix) && len(key) == len(rawdb.SnapshotStoragePrefix)+2*common.HashLength
		require.Falsef(t, isSnapAccount || isSnapStorage, "snapshot key %#x remains", key)
	}
	require.NoError(t, it.Error(), "iterating database")
}

// TestPrepareDB tests every combination of configured scheme and disk state.
//
//nolint:paralleltest // modifies package-level batch sizes
func TestPrepareDB(t *testing.T) {
	// Small batches exercise many Firewood commits and iterator re-seeks.
	setMigrationBatchSizes(t, 3, 2)

	type outcome int
	const (
		untouched outcome = iota
		migrated
		deletedOnly // HashDB state deleted without a copy
	)

	tests := []struct {
		name    string
		config  Config
		setup   func(t *testing.T, db ethdb.Database, dataDir string) common.Hash
		wantErr error
		want    outcome
	}{
		{
			name:   "hash/hashdb_state",
			config: hashConfig(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				return writeHashDBChain(t, db)
			},
		},
		{
			name:   "hash/after_copied",
			config: hashConfig(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				require.NoError(t, writeMigrationPhase(db, migrationCopied), "writeMigrationPhase()")
				return writeHashDBChain(t, db)
			},
			wantErr: ErrMigratedToFirewood,
		},
		{
			name:   "hash/after_done",
			config: hashConfig(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				require.NoError(t, writeMigrationPhase(db, migrationDone), "writeMigrationPhase()")
				return common.Hash{}
			},
			wantErr: ErrMigratedToFirewood,
		},
		{
			name:   "firewood/fresh",
			config: firewoodConfig(),
			setup: func(*testing.T, ethdb.Database, string) common.Hash {
				return common.Hash{}
			},
		},
		{
			name:   "firewood/no_hashdb_state",
			config: firewoodConfig(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				writeHeaders(t, db, common.Hash{1}, common.Hash{2})
				return common.Hash{}
			},
		},
		{
			name:   "firewood/migrate",
			config: firewoodConfig(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				return writeHashDBChain(t, db)
			},
			want: migrated,
		},
		{
			name:   "firewood/migrate_with_snapshot",
			config: firewoodConfig(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				root := writeHashDBChain(t, db)
				tdb := triedb.NewDatabase(db, hashConfig().TrieDBConfig(t.TempDir(), loggingtest.New(t, logging.Debug)))
				snaps, err := snapshot.New(snapshot.Config{CacheSize: 1}, db, tdb, root)
				require.NoError(t, err, "snapshot.New()")
				snaps.Release()
				require.NoError(t, tdb.Close(), "triedb.Close()")
				require.Equal(t, root, rawdb.ReadSnapshotRoot(db), "snapshot root")
				return root
			},
			want: migrated,
		},
		{
			name:   "firewood/genesis_only",
			config: firewoodConfig(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				writeHeaders(t, db, writeHashDBState(t, db, 8))
				return types.EmptyRootHash
			},
			want: deletedOnly,
		},
		{
			name:   "firewood/archival_marker",
			config: firewoodConfig(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				require.NoError(t, customrawdb.WritePruningDisabled(db), "WritePruningDisabled()")
				return writeHashDBChain(t, db)
			},
			wantErr: ErrMigrateArchival,
		},
		{
			name: "firewood/archival_config",
			config: func() Config {
				c := firewoodConfig()
				c.Archival = true
				return c
			}(),
			setup: func(t *testing.T, db ethdb.Database, _ string) common.Hash {
				return writeHashDBChain(t, db)
			},
			wantErr: ErrMigrateArchival,
		},
		{
			name:   "firewood/firewood_not_empty",
			config: firewoodConfig(),
			setup: func(t *testing.T, db ethdb.Database, dataDir string) common.Hash {
				writeGarbageFirewood(t, dataDir)
				return writeHashDBChain(t, db)
			},
			wantErr: ErrFirewoodNotEmpty,
		},
		{
			// A partial copy from an interrupted migration is discarded.
			name:   "firewood/resume_copying",
			config: firewoodConfig(),
			setup: func(t *testing.T, db ethdb.Database, dataDir string) common.Hash {
				writeGarbageFirewood(t, dataDir)
				require.NoError(t, writeMigrationPhase(db, migrationCopying), "writeMigrationPhase()")
				return writeHashDBChain(t, db)
			},
			want: migrated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := rawdb.NewMemoryDatabase()
			dataDir := t.TempDir()
			log := loggingtest.New(t, logging.Debug)
			root := tt.setup(t, db, dataDir)
			before, err := readMigrationPhase(db)
			require.NoError(t, err, "readMigrationPhase()")

			err = PrepareDB(t.Context(), db, tt.config, dataDir, log)
			require.ErrorIs(t, err, tt.wantErr, "PrepareDB()")
			if err != nil {
				return
			}

			switch tt.want {
			case untouched:
				requirePhase(t, db, before)
				if root != (common.Hash{}) {
					require.True(t, rawdb.HasLegacyTrieNode(db, root), "HashDB state MUST be kept")
				}
			case migrated:
				requireHashDBStateDeleted(t, db)
				require.Equal(t, root, firewoodRoot(t, dataDir), "Firewood root")
				require.Equal(t, []byte{0}, rawdb.ReadCode(db, crypto.Keccak256Hash([]byte{0})), "code MUST be kept")
			case deletedOnly:
				requireHashDBStateDeleted(t, db)
				require.Equal(t, root, firewoodRoot(t, dataDir), "Firewood root")
			}

			// Preparing again is a no-op.
			require.NoError(t, PrepareDB(t.Context(), db, tt.config, dataDir, log), "PrepareDB() again")
		})
	}
}

func TestLastCommittedHashDBRoot(t *testing.T) {
	var (
		committedA = common.Hash{0xa}
		committedC = common.Hash{0xc}
	)
	db := rawdb.NewMemoryDatabase()
	rawdb.WriteLegacyTrieNode(db, committedA, []byte{1})
	rawdb.WriteLegacyTrieNode(db, committedC, []byte{1})
	writeHeaders(t, db, committedA, common.Hash{0xb}, committedC, common.Hash{0xd})

	tests := []struct {
		from       uint64
		wantRoot   common.Hash
		wantHeight uint64
	}{
		{from: 3, wantRoot: committedC, wantHeight: 2},
		{from: 2, wantRoot: committedC, wantHeight: 2},
		{from: 1, wantRoot: committedA, wantHeight: 0},
	}
	for _, tt := range tests {
		root, height, err := lastCommittedHashDBRoot(db, tt.from)
		require.NoErrorf(t, err, "lastCommittedHashDBRoot(%d)", tt.from)
		require.Equalf(t, tt.wantRoot, root, "lastCommittedHashDBRoot(%d) root", tt.from)
		require.Equalf(t, tt.wantHeight, height, "lastCommittedHashDBRoot(%d) height", tt.from)
	}

	empty := rawdb.NewMemoryDatabase()
	writeHeaders(t, empty, common.Hash{1}, common.Hash{2})
	_, _, err := lastCommittedHashDBRoot(empty, 1)
	require.ErrorIs(t, err, errNoCommittedHashDBRoot, "lastCommittedHashDBRoot() without committed state")
}

// TestMigrateResumesDeletion asserts that a migration interrupted after the
// copy only deletes the remaining HashDB state.
//
//nolint:paralleltest // modifies package-level batch sizes
func TestMigrateResumesDeletion(t *testing.T) {
	setMigrationBatchSizes(t, migrationBatchOps, 3)

	db := rawdb.NewMemoryDatabase()
	for i := range 25 {
		require.NoError(t, db.Put(common.Hash{byte(i), 0xaa}.Bytes(), []byte{1}), "Put(trie node)")
	}
	rawdb.WriteSnapshotRoot(db, common.Hash{1})
	rawdb.WriteAccountSnapshot(db, common.Hash{2}, []byte{3})
	rawdb.WriteStorageSnapshot(db, common.Hash{2}, common.Hash{4}, []byte{5})
	codeHash := common.Hash{6}
	rawdb.WriteCode(db, codeHash, []byte{7})
	keep := []byte("not-a-trie-node")
	require.NoError(t, db.Put(keep, []byte{8}), "Put()")
	require.NoError(t, writeMigrationPhase(db, migrationCopied), "writeMigrationPhase()")

	require.NoError(t, PrepareDB(t.Context(), db, firewoodConfig(), t.TempDir(), loggingtest.New(t, logging.Debug)), "PrepareDB()")

	requireHashDBStateDeleted(t, db)
	require.Equal(t, []byte{7}, rawdb.ReadCode(db, codeHash), "code MUST be kept")
	got, err := db.Get(keep)
	require.NoError(t, err, "Get(non-trie key)")
	require.Equal(t, []byte{8}, got, "non-trie keys MUST be kept")
}

// TestCopySnapshot asserts that copying a snapshot into Firewood reproduces
// the HashDB root.
//
//nolint:paralleltest // modifies package-level batch sizes
func TestCopySnapshot(t *testing.T) {
	setMigrationBatchSizes(t, 7, hashDBDeleteBatch)

	db := rawdb.NewMemoryDatabase()
	root := writeHashDBState(t, db, 64)

	log := loggingtest.New(t, logging.Debug)
	tdb := triedb.NewDatabase(db, hashConfig().TrieDBConfig(t.TempDir(), log))
	t.Cleanup(func() { require.NoError(t, tdb.Close(), "Close()") })
	snaps, err := snapshot.New(snapshot.Config{CacheSize: 1}, db, tdb, root)
	require.NoError(t, err, "snapshot.New()")
	t.Cleanup(snaps.Release)

	fw, err := firewood.New(firewood.DefaultConfig(t.TempDir(), log))
	require.NoError(t, err, "firewood.New()")
	t.Cleanup(func() { require.NoError(t, fw.Close(), "Close()") })

	require.NoError(t, copySnapshot(t.Context(), snaps, root, fw.Firewood, log), "copySnapshot()")
	require.Equal(t, root, common.Hash(fw.Firewood.Root()), "Firewood root after copy")
}
