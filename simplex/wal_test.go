// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex/wal"
)

// writeWAL writes a WAL with sequence number [seq] to [dir], containing [record].
func writeWAL(t *testing.T, dir string, seq uint64, record string) {
	w := wal.New(filepath.Join(dir, walFileName(seq)))
	require.NoError(t, w.Append([]byte(record)))
	require.NoError(t, w.Close())
}

// readWALs returns an array of strings representing the first entries in wals.
func readWALs(t *testing.T, wals []wal.DeletableWAL) []string {
	records := make([]string, 0, len(wals))
	for _, w := range wals {
		entries, err := w.ReadAll()
		require.NoError(t, err)
		require.Len(t, entries, 1)
		records = append(records, string(entries[0]))
	}
	return records
}

func TestWALFileName(t *testing.T) {
	require := require.New(t)

	require.Equal("42.wal", walFileName(42))

	seq, err := parseWALSeq(walFileName(42))
	require.NoError(err)
	require.Equal(uint64(42), seq)
}

func TestParseWALSeq(t *testing.T) {
	tests := []struct {
		name        string
		fileName    string
		expectedSeq uint64
		expectedErr error
	}{
		{
			name:        "valid",
			fileName:    "12.wal",
			expectedSeq: 12,
		},
		{
			name:        "zero",
			fileName:    "0.wal",
			expectedSeq: 0,
		},
		{
			name:        "leading zeros",
			fileName:    "007.wal",
			expectedErr: errInvalidWALFileName,
		},
		{
			name:        "empty sequence",
			fileName:    ".wal",
			expectedErr: errInvalidWALFileName,
		},
		{
			name:        "wrong extension",
			fileName:    "12.log",
			expectedErr: errInvalidWALFileName,
		},
		{
			name:        "shorter than extension",
			fileName:    "wal",
			expectedErr: errInvalidWALFileName,
		},
		{
			name:        "negative",
			fileName:    "-1.wal",
			expectedErr: errInvalidWALFileName,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)

			seq, err := parseWALSeq(tt.fileName)
			require.ErrorIs(err, tt.expectedErr)
			require.Equal(tt.expectedSeq, seq)
		})
	}
}

func TestOpenWALsCreatesDir(t *testing.T) {
	require := require.New(t)

	dir := filepath.Join(t.TempDir(), "wal")

	wals, _, err := openWALs(dir)
	require.NoError(err)
	require.Empty(wals)

	info, err := os.Stat(dir)
	require.NoError(err)
	require.True(info.IsDir())
}

// TestOpenWALsMissingParent ensures [openWALs] does not create missing parents
// of the WAL directory.
func TestOpenWALsMissingParent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing", "wal")

	_, _, err := openWALs(dir)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

// TestOpenWALsInOrder ensures WALs are returned in order of their sequence.
func TestOpenWALsInOrder(t *testing.T) {
	require := require.New(t)

	dir := t.TempDir()

	writeWAL(t, dir, 10, "10")
	writeWAL(t, dir, 1, "1")
	writeWAL(t, dir, 2, "2")

	// Non-wal records should be skipped
	require.NoError(os.WriteFile(filepath.Join(dir, "not-a-wal.txt"), []byte("x"), 0o600))
	require.NoError(os.Mkdir(filepath.Join(dir, "dir"+walFileExtension), 0o700))

	wals, _, err := openWALs(dir)
	require.NoError(err)
	require.Equal([]string{"1", "2", "10"}, readWALs(t, wals))
}

func TestOpenWALsInvalidName(t *testing.T) {
	tests := []struct {
		name     string
		fileName string
	}{
		{
			name:     "not a number",
			fileName: "abc" + walFileExtension,
		},
		{
			name:     "leading zeros",
			fileName: "042" + walFileExtension,
		},
		{
			name:     "negative",
			fileName: "-1" + walFileExtension,
		},
		{
			name:     "overflows uint64",
			fileName: "18446744073709551616" + walFileExtension,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, tt.fileName), nil, 0o600))

			_, _, err := openWALs(dir)
			require.ErrorIs(t, err, errInvalidWALFileName)
		})
	}
}

func TestWALCreator(t *testing.T) {
	require := require.New(t)

	dir := filepath.Join(t.TempDir(), "wal")
	_, c, err := openWALs(dir)
	require.NoError(err)

	// create many WALs
	for _, record := range []string{"0", "1", "2"} {
		w, err := c.create()
		require.NoError(err)
		require.NoError(w.Append([]byte(record)))
		require.NoError(w.Close())
	}

	for seq := range uint64(3) {
		require.FileExists(filepath.Join(dir, walFileName(seq)))
	}

	wals, _, err := openWALs(dir)
	require.NoError(err)
	require.Equal([]string{"0", "1", "2"}, readWALs(t, wals))
}

// TestWALCreatorWithExistingWALs ensures that a WALCreator can properly
// initialize when WALs already exist in the directory.
func TestWALCreatorWithExistingWALs(t *testing.T) {
	require := require.New(t)

	dir := t.TempDir()
	writeWAL(t, dir, 5, "5")
	writeWAL(t, dir, 41, "41")

	_, c, err := openWALs(dir)
	require.NoError(err)

	w, err := c.create()
	require.NoError(err)
	require.NoError(w.Append([]byte("42")))
	require.NoError(w.Close())

	require.FileExists(filepath.Join(dir, walFileName(42)))

	wals, _, err := openWALs(dir)
	require.NoError(err)
	require.Equal([]string{"5", "41", "42"}, readWALs(t, wals))
}

func TestWALCreatorDoesNotReuseExistingFile(t *testing.T) {
	dir := t.TempDir()

	_, c, err := openWALs(dir)
	require.NoError(t, err)

	// A WAL that appears after the creator was made must not be reused.
	writeWAL(t, dir, 0, "existing")

	_, err = c.create()
	require.ErrorIs(t, err, fs.ErrExist)
}
