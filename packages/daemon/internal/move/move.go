//go:build !js

// Package move renames files without the risk of losing the one at the new place.
package move

import (
	"io/fs"
	"os"
)

// NoReplace renames the entry from to to, unless something is at to: then it fails with fs.ErrExist and both stay. The system does it in one step where it and the file system can, so that nothing that comes there at the same moment is lost.
func NoReplace(from, to string) error {
	known, err := noReplace(from, to)
	if !known {
		if _, err := os.Lstat(to); err == nil {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrExist}
		}
		return os.Rename(from, to)
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
