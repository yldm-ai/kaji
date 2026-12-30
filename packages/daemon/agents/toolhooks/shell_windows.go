package toolhooks

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"syscall"
)

func shell(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, cmp.Or(os.Getenv("ComSpec"), "cmd"))
	// cmd does not read arguments as other programs do, so the usual escapes would end up in the command. With /S it takes off the outer quotes only.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /D /S /C "` + command + `"`}
	return cmd
}
