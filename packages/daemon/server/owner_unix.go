//go:build unix

package server

import (
	"io/fs"
	"syscall"
)

// ownerUID returns the user that a file belongs to.
func ownerUID(info fs.FileInfo) (uid int, known bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
