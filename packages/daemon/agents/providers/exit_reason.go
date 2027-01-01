//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
)

// harnessExitGrace is how long a provider process whose output ended may take to exit, and how long a child it left behind may hold its stderr open.
const harnessExitGrace = 2 * time.Second

// harnessCommand builds the command of a provider that is asked over its own protocol to stop. Killing it as soon as ctx ends would leave the commands it runs behind, so the end of ctx or a call of end only starts harnessExitGrace, after which the process is killed and its pipes are closed, even those a child still holds.
func harnessCommand(ctx context.Context, bin string, args ...string) (cmd *exec.Cmd, end context.CancelFunc) {
	ctx, end = context.WithCancel(ctx)
	cmd = exec.CommandContext(ctx, bin, args...)
	cmd.Env = childenv.Environ()
	cmd.Cancel = func() error { return nil }
	cmd.WaitDelay = harnessExitGrace
	return cmd, end
}

// oneShotCommand is the command of a turn that is one process, which ends with ctx together with what it started: the agent itself may be a child of a launcher such as npx, and would go on and keep the output open.
func oneShotCommand(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = childenv.Environ()
	procgroup.KillOnCancel(cmd)
	cmd.WaitDelay = harnessExitGrace
	return cmd
}

// waitHarness is cmd.Wait for a process whose children may outlive it: with cmd.WaitDelay set, one that still holds stderr does not make a clean exit a failure.
func waitHarness(cmd *exec.Cmd) error {
	err := cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

// harnessExitError replaces err, when it only says that the process went away (io.EOF), with why: what the process wrote to stderr, else how it exited. It reaps the process once drained says that its output was read to the end, so stderr is complete. Other errors are returned as they are, and a canceled turn stays canceled.
func harnessExitError(ctx context.Context, label string, err error, cmd *exec.Cmd, drained <-chan struct{}, stderr *lockedBuffer) error {
	return harnessExitReason(ctx, label, err, cmd, func() error { return waitHarness(cmd) }, drained, stderr)
}

// harnessExitReason is harnessExitError for a process that somebody else may reap as well, with wait.
func harnessExitReason(ctx context.Context, label string, err error, cmd *exec.Cmd, wait func() error, drained <-chan struct{}, stderr *lockedBuffer) error {
	if !errors.Is(err, io.EOF) {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	kill := time.AfterFunc(harnessExitGrace, func() { procgroup.Kill(cmd) })
	<-drained
	waitErr := wait()
	kill.Stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return errors.New(msg)
	}
	if waitErr != nil {
		return fmt.Errorf("%s exited before the turn completed: %w", label, waitErr)
	}
	return fmt.Errorf("%s exited before the turn completed", label)
}
