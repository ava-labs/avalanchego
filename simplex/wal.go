// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ava-labs/avalanchego/graft/simplex/wal"
)

const (
	walFileExtension = ".wal"
	// walFormat is zero-padded and in UTC so that the lexicographic order of
	// WAL file names matches their creation order.
	walFormat      = "2006-01-02_15-04-05.000"
	walPermissions = 0o700
)

// getWALs returns the WALs in [dir], ordered from oldest to newest.
// [dir] is created if it does not exist.
//
// The order matters: the last WAL is the one appended to, and
// records are replayed in the order of the returned WALs.
func getWALs(dir string) ([]wal.DeletableWAL, error) {
	if err := os.MkdirAll(dir, walPermissions); err != nil {
		return nil, fmt.Errorf("failed to create WAL directory %q: %w", dir, err)
	}

	// os.ReadDir returns the entries sorted by file name, which is creation order.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read WAL directory %q: %w", dir, err)
	}

	var wals []wal.DeletableWAL
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != walFileExtension {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		wals = append(wals, wal.New(path))
	}
	return wals, nil
}

// newWALCreator returns a [wal.Creator] that creates WALs in [dir],
// named after their creation time.
func newWALCreator(dir string) wal.Creator {
	return func() (wal.DeletableWAL, error) {
		path := filepath.Join(dir, time.Now().UTC().Format(walFormat)+walFileExtension)
		// esnure the same name doesn't exist
		if _, err := os.Stat(path); err == nil {
			return nil, fmt.Errorf("WAL %q already exists", path)
		}
		return wal.New(path), nil
	}
}
