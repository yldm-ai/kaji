//go:build !js

package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestNamesThatAreOptionsAreRefused gives git names that it would read as options. The refusal names the value, and git's help for the command is not what the user gets.
func TestNamesThatAreOptionsAreRefused(t *testing.T) {
	r := newTestRepo(t)
	before := r.git("worktree", "list") + r.git("branch", "--list")
	for name, try := range map[string]func() error{
		"a new branch": func() error {
			_, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: r.dir, Branch: "--on"})
			return err
		},
		"a base": func() error {
			_, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: r.dir, Branch: "feat/x", BaseBranch: "--on"})
			return err
		},
		"a ref to branch off": func() error {
			_, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: r.dir, Action: protocol.WorktreeActionBranchOff, Branch: "feat/x", RefName: "--on"})
			return err
		},
		"a branch to check out": func() error {
			_, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: r.dir, Action: protocol.WorktreeActionCheckout, RefName: "--on"})
			return err
		},
		"a branch to switch to": func() error { return r.svc.SwitchBranch(r.ctx, r.dir, "--on", true) },
	} {
		if err := try(); err == nil || !strings.HasPrefix(err.Error(), "invalid ") || !strings.HasSuffix(err.Error(), `"--on"`) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if after := r.git("worktree", "list") + r.git("branch", "--list"); after != before {
		t.Errorf("a refused name left something behind:\n%s\nbefore:\n%s", after, before)
	}
}

// TestValuesThatAreOptionsAreRefused gives the other values that git gets by their place alone: a folder, a base to compare with, the branch of a moved session and an address to clone.
func TestValuesThatAreOptionsAreRefused(t *testing.T) {
	r := newTestRepo(t)
	written := filepath.Join(r.root, "written")
	refs := func() string { return r.git("worktree", "list") + r.git("for-each-ref") }
	before := refs()
	for name, try := range map[string]func() error{
		"a folder": func() error {
			_, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: r.dir, Branch: "feat/x", BaseBranch: "main", TargetDir: "--force"})
			return err
		},
		"a base to compare with": func() error {
			_, err := r.svc.BranchDiff(r.ctx, r.dir, "--output="+written)
			return err
		},
		"the branch of a moved session": func() error {
			_, err := r.svc.PrepareMoveBranch(r.ctx, r.dir, protocol.SessionMoveGit{Branch: "--on", HeadSHA: r.git("rev-parse", "HEAD")}, "", "kaji/moved")
			return err
		},
		"an address": func() error {
			_, _, err := RemoteAddress("-u@example.com:owner/repo", "")
			return err
		},
	} {
		if err := try(); err == nil || !strings.HasPrefix(err.Error(), "invalid ") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if after := refs(); after != before {
		t.Errorf("a refused value left something behind:\n%s\nbefore:\n%s", after, before)
	}
	if _, err := os.Stat(written); !os.IsNotExist(err) {
		t.Errorf("git wrote a file: %v", err)
	}
}
