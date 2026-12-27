//go:build !js

// Package gitbin runs git and says when this computer has none.
package gitbin

import (
	"context"
	"errors"
	"os/exec"
	"sync/atomic"
	"time"
)

// ErrMissing is why a command of Command fails on a computer without git.
var ErrMissing = errors.New("git is not installed on this computer")

// lookAgain is how long git counts as missing before the next look, so that a page full of questions about a repository looks once.
const lookAgain = 2 * time.Second

var (
	found   atomic.Bool
	missing atomic.Int64 // when git was last looked for in vain, in Unix nanoseconds
	look    = installed
)

// Missing reports whether this computer has no git. It never starts git itself.
func Missing() bool {
	if found.Load() {
		return false
	}
	if at := missing.Load(); at != 0 && time.Since(time.Unix(0, at)) < lookAgain {
		return true
	}
	if look() {
		found.Store(true)
		return false
	}
	missing.Store(time.Now().UnixNano())
	return true
}

// Command is exec.CommandContext for git. Without git the command fails with ErrMissing before anything starts.
func Command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	if Missing() {
		cmd.Err = ErrMissing
	}
	return cmd
}
