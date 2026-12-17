// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"bytes"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"github.com/ava-labs/firewood-go/ffi"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/ethdb"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/ava-labs/libevm/params"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
	"github.com/ava-labs/avalanchego/vms/evm/saedb"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"

	saeparams "github.com/ava-labs/avalanchego/vms/evm/params"
)

var (
	migrationContract = common.Address{0xc0, 0x17}
	migrationCode     = []byte{0x60, 0x00, 0x60, 0x00, 0xf3} // PUSH1 0 PUSH1 0 RETURN
	migrationSlot     = common.Hash{0x01}
	migrationValue    = common.Hash{0x02}
)

// withMigrationAlloc adds a contract with code and storage to the genesis, so
// that migrations copy more than plain accounts.
func withMigrationAlloc() sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.genesis.Alloc[migrationContract] = types.Account{
			Code:    migrationCode,
			Storage: map[common.Hash]common.Hash{migrationSlot: migrationValue},
			Balance: big.NewInt(1),
		}
		// An account with no storage or code.
		c.genesis.Alloc[common.Address{0xee}] = types.Account{Balance: big.NewInt(1)}
	})
}

func requireHashDBStateDeleted(t *testing.T, db ethdb.Database) {
	t.Helper()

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

func requireMigratedState(t *testing.T, sut *SUT) {
	t.Helper()
	root := sut.rawVM.exec.LastExecuted().PostExecutionStateRoot()
	sdb, err := sut.rawVM.exec.StateDB(root)
	require.NoErrorf(t, err, "StateDB(%#x)", root)
	require.Equal(t, migrationValue, sdb.GetState(migrationContract, migrationSlot), "GetState() of migrated contract")
	require.Equal(t, migrationCode, sdb.GetCode(migrationContract), "GetCode() of migrated contract")
}

// TestMigrateHashDBToFirewood runs a HashDB node, then restarts it with the
// Firewood scheme, which migrates its state automatically.
func TestMigrateHashDBToFirewood(t *testing.T) {
	t.Parallel()

	const commitInterval = 16
	tests := []struct {
		name      string
		numBlocks int
		snapshot  bool
	}{
		{
			name: "genesis",
		},
		{
			name:     "genesis_with_snapshot",
			snapshot: true,
		},
		{
			name:      "before_first_trie_commit",
			numBlocks: 10,
		},
		{
			name:      "after_trie_commit",
			numBlocks: commitInterval + 5,
		},
		{
			name:      "after_trie_commit_with_snapshot",
			numBlocks: commitInterval + 5,
			snapshot:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var srcDB database.Database
			srcHDB := saetest.NewHeightIndexDB()
			dataDir := t.TempDir()
			shared := func(c *sutConfig) {
				c.logLevel = logging.Warn
				c.dataDir = dataDir
				if tt.snapshot {
					c.vmConfig.DBConfig.SnapshotCacheMiB = 1
				}
			}

			sutOpt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
			ctx, src := newSUT(t, 1, sutOpt, withExecResultsDB(srcHDB), withCommitInterval(commitInterval), withMigrationAlloc(), options.Func[sutConfig](func(c *sutConfig) {
				srcDB = c.db
				shared(c)
			}))
			for range tt.numBlocks {
				vmTime.Advance(850 * time.Millisecond)
				b := src.runConsensusLoop(t, src.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
					To:        &common.Address{},
					Gas:       params.TxGas,
					GasFeeCap: big.NewInt(1),
				}))
				require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
			}
			src.close()

			migratedDB := saetest.CopyDB(t, srcDB)
			migratedHDB := srcHDB.Clone()
			_, sut := newSUT(t, 1, sutOpt, withExecResultsDB(migratedHDB), withCommitInterval(commitInterval), withMigrationAlloc(), withFirewood(), options.Func[sutConfig](func(c *sutConfig) {
				c.db = migratedDB
				shared(c)
			}))

			requireConsensusCriticalBlocks(t, src, sut)
			requireHashDBStateDeleted(t, sut.db)
			requireMigratedState(t, sut)

			t.Run("settle_after_recovery", func(t *testing.T) {
				vmTime.AdvanceToSettle(ctx, t, sut.lastAcceptedBlock(t))
				tx := src.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
					To:        &common.Address{},
					Gas:       params.TxGas,
					GasFeeCap: big.NewInt(1),
				})
				b := sut.runConsensusLoop(t, tx)
				require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
			})

			t.Run("restart", func(t *testing.T) {
				want := sut.lastAcceptedBlock(t).Hash()
				sut.close()

				t.Run("with_hash_scheme", func(t *testing.T) {
					_, err := tryNewSUT(t, 1, sutOpt, withExecResultsDB(migratedHDB.Clone()), withCommitInterval(commitInterval), withMigrationAlloc(), options.Func[sutConfig](func(c *sutConfig) {
						c.db = saetest.CopyDB(t, migratedDB)
						shared(c)
					}))
					require.ErrorIs(t, err, saedb.ErrMigratedToFirewood, "Initialize() with hash scheme after migration")
				})

				t.Run("with_firewood_scheme", func(t *testing.T) {
					_, restarted := newSUT(t, 1, sutOpt, withExecResultsDB(migratedHDB.Clone()), withCommitInterval(commitInterval), withMigrationAlloc(), withFirewood(), options.Func[sutConfig](func(c *sutConfig) {
						c.db = saetest.CopyDB(t, migratedDB)
						shared(c)
					}))
					require.Equal(t, want, restarted.lastAcceptedBlock(t).Hash(), "last accepted block after restart")
					requireHashDBStateDeleted(t, restarted.db)
					requireMigratedState(t, restarted)
				})
			})
		})
	}
}

// newSettledHashDBSource returns the database and execution results of a
// stopped HashDB node that has settled at least one block after genesis.
func newSettledHashDBSource(t *testing.T, opts ...sutOption) (database.Database, saetest.ClonableHeightIndex, sutOption) {
	t.Helper()

	timeOpt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	var db database.Database
	xdb := saetest.NewHeightIndexDB()
	opts = append([]sutOption{timeOpt, withExecResultsDB(xdb), options.Func[sutConfig](func(c *sutConfig) {
		db = c.db
		c.logLevel = logging.Warn
	})}, opts...)
	ctx, src := newSUT(t, 1, opts...)

	for range 2 {
		b := src.runConsensusLoop(t, src.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:        &common.Address{},
			Gas:       params.TxGas,
			GasFeeCap: big.NewInt(1),
		}))
		vmTime.AdvanceToSettle(ctx, t, b)
	}
	src.runConsensusLoop(t)
	require.Positive(t, src.rawVM.last.settled.Load().Height(), "settled height")
	src.close()
	return db, xdb, timeOpt
}

func TestMigrateRefusesArchival(t *testing.T) {
	t.Parallel()

	db, xdb, timeOpt := newSettledHashDBSource(t, withArchival())
	_, err := tryNewSUT(t, 1, timeOpt, withExecResultsDB(xdb.Clone()), withFirewood(), withDB(saetest.CopyDB(t, db)), options.Func[sutConfig](func(c *sutConfig) {
		c.logLevel = logging.Warn
	}))
	require.ErrorIs(t, err, saedb.ErrMigrateArchival, "Initialize() migrating an archival database")
}

// writeGarbageFirewood writes a Firewood database whose root is neither empty
// nor the genesis root.
func writeGarbageFirewood(t *testing.T, dataDir string) {
	t.Helper()
	fw, err := firewood.New(firewood.DefaultConfig(filepath.Join(dataDir, saedb.FirewoodDirectory), loggingtest.New(t, logging.Debug)))
	require.NoError(t, err, "firewood.New()")
	_, err = fw.Firewood.Update([]ffi.BatchOp{ffi.Put(common.Hash{0xff}.Bytes(), []byte{0x01})})
	require.NoError(t, err, "Update()")
	require.NoError(t, fw.Close(), "Close()")
}

// TestMigrateFirewoodNotEmpty asserts that existing Firewood state is never
// discarded by a migration.
func TestMigrateFirewoodNotEmpty(t *testing.T) {
	t.Parallel()

	db, xdb, timeOpt := newSettledHashDBSource(t, withMigrationAlloc())
	dataDir := t.TempDir()
	writeGarbageFirewood(t, dataDir)

	_, err := tryNewSUT(t, 1, timeOpt, withExecResultsDB(xdb.Clone()), withMigrationAlloc(), withFirewood(), withDB(saetest.CopyDB(t, db)), options.Func[sutConfig](func(c *sutConfig) {
		c.logLevel = logging.Warn
		c.dataDir = dataDir
	}))
	require.ErrorIs(t, err, saedb.ErrFirewoodNotEmpty, "Initialize()")
}
