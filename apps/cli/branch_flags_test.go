//go:build !js

package main

import (
	"strings"
	"testing"
)

// TestBranchFlagsRefuseOptions forgets the value of a flag that names a branch, which then takes the next flag for it. No daemon is asked, and none answers at the address.
func TestBranchFlagsRefuseOptions(t *testing.T) {
	for _, args := range [][]string{
		{"run", "--worktree", "--on", "auto", "hello"},
		{"run", "--new-workspace", "worktree", "--new-branch", "--on", "auto", "hello"},
		{"run", "--base", "--on", "auto", "hello"},
		{"control", "register", "KEY", "hello", "--new-branch", "--base", "main"},
		{"workspace", "create", "--branch", "--mode", "checkout-branch"},
		{"worktree", "create", "--branch", "--cwd", "."},
		{"board", "set", "--base-branch", "--name", "x"},
		{"arena", "launch", "--base", "--cwd", ".", "hello"},
		{"checkout", "switch", "--create", "--", "--detach"},
		{"plugin", "install", "git:owner/repo", "--ref", "--yes"},
		{"plugin", "update", "review", "--ref", "--yes"},
	} {
		out, err := runCLI(t, append([]string{"--host", "127.0.0.1:1"}, args...)...)
		if err == nil || !strings.Contains(err.Error(), `the name of a branch cannot begin with "-"`) {
			t.Errorf("kaji %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}
