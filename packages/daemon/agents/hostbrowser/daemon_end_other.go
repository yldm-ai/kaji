//go:build !linux && !js

package hostbrowser

import "os/exec"

// endWithDaemon has nothing to add here: watch ends the browser of a daemon that was killed.
func endWithDaemon(*exec.Cmd) {}
