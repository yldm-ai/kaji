//go:build !js && !windows

package server

import (
	"io/fs"
	"os"
	"syscall"
)

func fileOwnedByOther(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) != os.Geteuid()
}
