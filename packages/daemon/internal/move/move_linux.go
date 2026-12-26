//go:build linux && !android

package move

import (
	"errors"

	"golang.org/x/sys/unix"
)

// noReplace reports false when the file system knows no such rename.
func noReplace(from, to string) (known bool, err error) {
	err = unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	for errors.Is(err, unix.EINTR) {
		err = unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	}
	return !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL), err
}
