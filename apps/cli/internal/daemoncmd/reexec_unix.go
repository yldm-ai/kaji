//go:build unix && !js

package daemoncmd

import (
	"os"

	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
)

// reexecDaemon replaces this process with a fresh copy of itself (same arguments, environment and log descriptors), keeping the PID a supervisor or the desktop app tracks.
func reexecDaemon(exe string) error {
	return selfupdate.Exec(exe, os.Args, os.Environ())
}
