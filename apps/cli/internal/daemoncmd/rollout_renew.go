//go:build !js

package daemoncmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
)

// rehearseFlag makes `kaji rollout watch` end where it would begin to watch. Another build of Kaji calls it by this name.
const rehearseFlag = "rehearse"

// rehearsalLimit ends a rehearsal that hangs. It asks git and gh, and the system can check a program for a while when it runs for the first time.
const rehearsalLimit = 2 * time.Minute

// newRenewal lets the watch with the command line args go on in the build that the daemon updated itself to, or returns nil where a process cannot replace its program. environ adds to an environment what this process took out of its own.
func newRenewal(args []string, environ func([]string) []string, log func(string, ...any)) *rollout.Renewal {
	if !selfupdate.Supported {
		return nil
	}
	env := func() []string { return environ(append(os.Environ(), NoForwardEnv+"=1")) }
	return &rollout.Renewal{
		Newer:    func() string { return NewerDaemonBuild(args[1:]) },
		Rehearse: func(ctx context.Context, binary string) error { return rehearseWatch(ctx, binary, args[1:], env()) },
		Replace:  func(binary string) error { return selfupdate.Exec(binary, args, env()) },
		Log:      log,
	}
}

// rehearseWatch runs the command line args in binary with rehearseFlag.
func rehearseWatch(ctx context.Context, binary string, args, env []string) error {
	limited, cancel := context.WithTimeout(ctx, rehearsalLimit)
	defer cancel()
	cmd := exec.CommandContext(limited, binary, append(slices.Clone(args), "--"+rehearseFlag)...)
	cmd.Env = env
	// Asked to end, it also ends what it started.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if limited.Err() != nil {
		err = fmt.Errorf("%w after %s", limited.Err(), rehearsalLimit)
	}
	// The last line of a command that fails is the error.
	said := strings.TrimSpace(string(out))
	return fmt.Errorf("its rehearsal failed: %w: %s", err, said[strings.LastIndexByte(said, '\n')+1:])
}
