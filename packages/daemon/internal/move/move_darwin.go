//go:build darwin

package move

import (
	"errors"

	"golang.org/x/sys/unix"
)

// noReplace reports false when the file system knows no such rename.
func noReplace(from, to string) (known bool, err error) {
	err = unix.RenamexNp(from, to, unix.RENAME_EXCL)
	for errors.Is(err, unix.EINTR) {
		err = unix.RenamexNp(from, to, unix.RENAME_EXCL)
	}
	return !errors.Is(err, unix.ENOTSUP), err
}
