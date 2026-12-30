//go:build !js && !windows

package toolhooks

import (
	"context"
	"os/exec"
)

func shell(ctx context.Context, command string) *exec.Cmd {
	if bash, err := exec.LookPath("bash"); err == nil {
		return exec.CommandContext(ctx, bash, "-c", command)
	}
	return exec.CommandContext(ctx, "/bin/sh", "-c", command)
}
