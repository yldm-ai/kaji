//go:build !js

// Package gitbin runs git and says when this computer has none.
package gitbin

import (
	"context"
	"errors"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
)

// ErrMissing is why a command of Command fails on a computer without git.
var ErrMissing = errors.New("git is not installed on this computer")

// lookAgain is how long a git that does not work counts as missing before the next look, so that a page full of questions about a repository looks once.
const lookAgain = 2 * time.Second

var (
	working atomic.Value // the path of the git that was found to work
	broken  atomic.Int64 // when a git was last found not to work, in Unix nanoseconds
	works   = usable
)

// Missing reports whether this computer has no git. It never starts git itself.
func Missing() bool {
	path, err := exec.LookPath("git")
	if err != nil {
		return true
	}
	if known, _ := working.Load().(string); known == path {
		return false
	}
	if at := broken.Load(); at != 0 && time.Since(time.Unix(0, at)) < lookAgain {
		return true
	}
	if works(path) {
		working.Store(path)
		return false
	}
	broken.Store(time.Now().UnixNano())
	return true
}

// Command is exec.CommandContext for git. Without git the command fails with ErrMissing before anything starts.
func Command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	// A repository's hooks, filters and credential helpers run with it.
	cmd.Env = childenv.Environ()
	if Missing() {
		cmd.Err = ErrMissing
	}
	return cmd
}
