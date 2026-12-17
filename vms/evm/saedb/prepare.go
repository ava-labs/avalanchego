// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package saedb

import (
	"context"
	"errors"
	"fmt"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/ethdb"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/graft/evm/customrawdb"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
)

// PrepareDB makes the state on disk usable with the [Config]'s scheme. It MUST
// be called before any trie database is opened on db (including to write the
// genesis state), and MAY take hours.
//
// If the scheme is Firewood and HashDB state is found, the HashDB state is
// migrated to Firewood and then deleted. The migration is resumable: progress
// is persisted in db, and HashDB state is only deleted once the Firewood state
// has been persisted and verified. Once HashDB state has started being
// deleted, the hash scheme can no longer be used.
//
// Only pruning nodes can be migrated, see [ErrMigrateArchival].
func PrepareDB(ctx context.Context, db ethdb.Database, c Config, dataDir string, log logging.Logger) error {
	phase, err := readMigrationPhase(db)
	if err != nil {
		return err
	}
	if c.Scheme != firewood.Scheme {
		if phase >= migrationCopied {
			return ErrMigratedToFirewood
		}
		return nil
	}

	hashDB := c
	hashDB.Scheme = rawdb.HashScheme
	m := &migration{
		db:       db,
		hashDB:   hashDB,
		firewood: c,
		dataDir:  dataDir,
		log:      log,
	}

	switch phase {
	case migrationDone:
		return nil
	case migrationCopied:
		log.Info("resuming deletion of HashDB state after Firewood migration")
		return m.deleteHashDBState(ctx)
	}

	if rawdb.ReadCanonicalHash(db, 0) == (common.Hash{}) {
		return nil // fresh database
	}
	if phase == migrationNotStarted {
		present, err := hashDBStatePresent(db)
		if err != nil || !present {
			return err
		}
	}

	if prevArchival, err := customrawdb.HasPruningDisabled(db); err != nil {
		return err
	} else if c.Archival || prevArchival {
		return ErrMigrateArchival
	}

	accepted, err := lastAcceptedHeight(db)
	if err != nil {
		return err
	}
	if accepted == 0 {
		// Only the genesis state exists, which the harness will write to
		// Firewood, so there is nothing to copy.
		log.Info("deleting HashDB genesis state before switching to Firewood")
		if err := m.resetFirewood(phase); err != nil {
			return err
		}
		if err := writeMigrationPhase(db, migrationCopied); err != nil {
			return err
		}
		return m.deleteHashDBState(ctx)
	}

	root, height, err := lastCommittedHashDBRoot(db, accepted)
	if err != nil {
		return err
	}
	log.Info("found HashDB state to migrate to Firewood",
		zap.Stringer("root", root),
		zap.Uint64("settled_by_height", height),
	)
	return m.migrate(ctx, phase, root)
}

// lastAcceptedHeight returns the height of the last-accepted block.
func lastAcceptedHeight(db ethdb.Reader) (uint64, error) {
	hash := rawdb.ReadHeadFastBlockHash(db)
	if hash == (common.Hash{}) {
		return 0, nil // only genesis has been written
	}
	height := rawdb.ReadHeaderNumber(db, hash)
	if height == nil {
		return 0, fmt.Errorf("no height for last-accepted block %s", hash)
	}
	return *height, nil
}

var errNoCommittedHashDBRoot = errors.New("no committed HashDB state root found")

// lastCommittedHashDBRoot returns the most recent settled state root, at or
// below the given height, whose state is committed to the HashDB. A header's
// root is the state root it settles, and pruning HashDBs only commit settled
// roots.
func lastCommittedHashDBRoot(db ethdb.Reader, from uint64) (common.Hash, uint64, error) {
	for height := from; ; height-- {
		hash := rawdb.ReadCanonicalHash(db, height)
		header := rawdb.ReadHeader(db, hash, height)
		if header == nil {
			return common.Hash{}, 0, fmt.Errorf("no canonical header at height %d", height)
		}
		if rawdb.HasLegacyTrieNode(db, header.Root) {
			return header.Root, height, nil
		}
		if height == 0 {
			return common.Hash{}, 0, errNoCommittedHashDBRoot
		}
	}
}
