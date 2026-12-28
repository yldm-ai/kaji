//go:build unix && !ios && !android

package daemontest

import (
	"os"
	"syscall"
)

// askToClose ends this process as `kaji daemon stop` does.
func askToClose() { _ = syscall.Kill(os.Getpid(), syscall.SIGTERM) }
