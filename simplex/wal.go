// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ava-labs/avalanchego/graft/simplex/wal"
)

const (
	walFileExtension = ".wal"
	// walDirPermissions are the permissions of the directory the WALs are stored in.
	walDirPermissions = 0o700
)

var errInvalidWALFileName = errors.New("invalid WAL file name")

// walFileName returns the file name of the WAL with sequence number [seq].
func walFileName(seq uint64) string {
	return strconv.FormatUint(seq, 10) + walFileExtension
}

// parseWALSeq returns the sequence number of the WAL file named [name].
func parseWALSeq(fileName string) (uint64, error) {
	seqStr, ok := strings.CutSuffix(fileName, walFileExtension)
	if !ok {
		return 0, fmt.Errorf("%w %q: missing %q suffix", errInvalidWALFileName, fileName, walFileExtension)
	}
	seq, err := strconv.ParseUint(seqStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w %q: %w", errInvalidWALFileName, fileName, err)
	}

	// Reject non-canonical names, such as ones with leading zeros.
	if seqStr != strconv.FormatUint(seq, 10) {
		return 0, fmt.Errorf("%w %q: expected %q", errInvalidWALFileName, fileName, walFileName(seq))
	}
	return seq, nil
}

// openWALs returns the WALs in [dir], ordered from oldest to newest, and a
// [walCreator] that creates new WALs in [dir] after them.
// [dir] is created if it does not exist, but its parent must already exist.
// Returns an error if a WAL file in [dir] is not named after a sequence number.
//
// The order matters: the last WAL is the one appended to, and
// records are replayed in the order of the returned WALs.
func openWALs(dir string) ([]wal.DeletableWAL, *walCreator, error) {
	dir = filepath.Clean(dir)
	if err := os.Mkdir(dir, walDirPermissions); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, nil, fmt.Errorf("failed to create WAL directory %q: %w", dir, err)
	}

	// Sync [dir]'s parent so that [dir] survives a crash if it was just created.
	if err := syncDir(filepath.Dir(dir)); err != nil {
		return nil, nil, err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read WAL directory %q: %w", dir, err)
	}

	// grab all the sequences
	var seqs []uint64
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != walFileExtension {
			continue
		}
		seq, err := parseWALSeq(entry.Name())
		if err != nil {
			return nil, nil, err
		}
		seqs = append(seqs, seq)
	}
	slices.Sort(seqs)

	// create the wals in-order of sequence
	wals := make([]wal.DeletableWAL, 0, len(seqs))
	for _, seq := range seqs {
		wals = append(wals, wal.New(filepath.Join(dir, walFileName(seq))))
	}

	creator := &walCreator{dir: dir}
	if len(seqs) > 0 {
		lastSeq := seqs[len(seqs)-1]
		if lastSeq == math.MaxUint64 {
			return nil, nil, fmt.Errorf("too many WALs in %q", dir)
		}
		creator.nextSeq = lastSeq + 1
	}
	return wals, creator, nil
}

var _ wal.Creator = (*walCreator)(nil).create

// walCreator creates WALs in a directory.
// Each WAL is named after a sequence number one higher than that of the previous WAL.
type walCreator struct {
	dir string

	nextSeq uint64
}

// create creates a new WAL
func (c *walCreator) create() (wal.DeletableWAL, error) {
	if c.nextSeq == math.MaxUint64 {
		return nil, fmt.Errorf("WAL sequence numbers in %q are exhausted", c.dir)
	}

	path := filepath.Join(c.dir, walFileName(c.nextSeq))
	// Create the file exclusively, so we fail rather than reuse an existing WAL.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, wal.WalPermissions)
	if err != nil {
		return nil, fmt.Errorf("failed to create WAL %q: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("failed to close WAL %q: %w", path, err)
	}
	if err := syncDir(c.dir); err != nil {
		return nil, err
	}

	c.nextSeq++
	return wal.New(path), nil
}

// syncDir flushes [dir]'s entries to persistent storage, so that files created
// in [dir] survive a crash.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("failed to open directory %q: %w", dir, err)
	}
	if err := errors.Join(d.Sync(), d.Close()); err != nil {
		return fmt.Errorf("failed to sync directory %q: %w", dir, err)
	}
	return nil
}
