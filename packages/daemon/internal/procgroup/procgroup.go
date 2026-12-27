//go:build !js

// Package procgroup stops a program together with the programs it started. A shell line, a package runner or git starts others, which go on when only the first one is killed, and which can hold its output open.
package procgroup

import "os/exec"

// Isolate starts cmd in its own process group (where the platform has them), so Kill also stops the children it spawns.
func Isolate(cmd *exec.Cmd) { isolate(cmd) }

// Kill kills cmd together with its process group. It does nothing to a cmd that has not started.
func Kill(cmd *exec.Cmd) {
	if cmd.Process != nil {
		kill(cmd)
	}
}

// KillOnCancel isolates cmd and makes the end of its context kill the whole group.
func KillOnCancel(cmd *exec.Cmd) {
	Isolate(cmd)
	cmd.Cancel = func() error {
		Kill(cmd)
		return nil
	}
}
