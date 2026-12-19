// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package perms

import (
	"os"
	"path/filepath"
)

type location struct {
	dir  string
	name string
}

// OpenAppend opens [name] under [dir] for appending, creating the file with
// [perm] permissions if it doesn't exist. If [override] is non-empty it is
// used in place of [dir] and is created if missing.
func OpenAppend(dir, override, name string, perm os.FileMode) (*os.File, error) {
	location := location{dir: dir, name: name}
	path := filepath.Join(location.dir, location.name)
	if override != "" {
		path := filepath.Join(override, location.name)
		if err := os.MkdirAll(filepath.Dir(path), ReadWriteExecute); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, perm)
}
