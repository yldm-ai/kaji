//go:build !js

package git

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (r *testRepo) amend(message string) error {
	return r.svc.Amend(r.ctx, protocol.CheckoutAmendRequest{Cwd: r.dir, Message: message}, "")
}

func refusedWith(t *testing.T, err error, code protocol.CheckoutErrorCode, words string) {
	t.Helper()
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || ce.Code != code || !strings.Contains(ce.Message, words) {
		t.Fatalf("err = %v, want %s with %q", err, code, words)
	}
}

// TestAmend writes the last commit anew with what is staged, with a new message or the one it has, and only its message when nothing is staged.
func TestAmend(t *testing.T) {
	r := newTestRepo(t)
	refusedWith(t, func() error {
		dir := t.TempDir()
		r.gitIn(dir, "init", "-q")
		return r.svc.Amend(r.ctx, protocol.CheckoutAmendRequest{Cwd: dir, Message: "x"}, "")
	}(), protocol.CheckoutErrNoCommit, "no commit yet")
	r.git("switch", "-q", "-c", "feature")
	refusedWith(t, r.amend("x"), protocol.CheckoutErrCommitShared, "main")
	r.write("login.go", "package login\n")
	r.commitAll("Add the login\n\nIt has a form.")
	parent := r.git("rev-parse", "HEAD^")

	last, err := r.svc.LastCommit(r.ctx, r.dir, "")
	if err != nil || last.Refused != nil || last.Message != "Add the login\n\nIt has a form." || last.Hash != strings.TrimSpace(r.git("rev-parse", "HEAD")) {
		t.Fatalf("last commit = %+v, %v", last, err)
	}

	r.write("login.go", "package login\n\n// Form is it.\n")
	r.write("other.go", "package login\n")
	r.git("add", "login.go")
	if err := r.amend(""); err != nil {
		t.Fatal(err)
	}
	if got := r.git("log", "-1", "--format=%B"); strings.TrimSpace(got) != last.Message {
		t.Fatalf("message = %q", got)
	}
	if got := r.git("show", "HEAD:login.go"); !strings.Contains(got, "Form is it") {
		t.Fatalf("the staged change is not in it: %q", got)
	}
	if got := r.git("status", "--porcelain"); strings.TrimSpace(got) != "?? other.go" {
		t.Fatalf("status = %q", got)
	}
	// The commit that the message was written for is gone.
	err = r.svc.Amend(r.ctx, protocol.CheckoutAmendRequest{Cwd: r.dir, Hash: last.Hash, Message: "x"}, "")
	refusedWith(t, err, protocol.CheckoutErrCommitChanged, "nothing was amended")

	tree := r.git("rev-parse", "HEAD^{tree}")
	if err := r.amend("Add the sign in\n\n# not a comment"); err != nil {
		t.Fatal(err)
	}
	if got := r.git("log", "-1", "--format=%B"); strings.TrimSpace(got) != "Add the sign in\n\n# not a comment" || r.git("rev-parse", "HEAD^{tree}") != tree || r.git("rev-parse", "HEAD^") != parent {
		t.Fatalf("the message alone: %q", got)
	}

	r.git("rm", "-q", "--cached", "login.go")
	refusedWith(t, r.amend("x"), protocol.CheckoutErrNotAllowed, "nothing would be left")
	r.git("add", "login.go")
	if err := os.WriteFile(filepath.Join(r.dir, ".git", "hooks", "pre-commit"), []byte("#!/bin/sh\necho lint says no\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	refusedWith(t, r.amend("x"), protocol.CheckoutErrCommitHookFailed, "")
}

// TestAmendLeavesSharedCommits refuses a commit that others may have built on: on the upstream branch, on a branch pushed without one, and on a base branch that is not the one that new work starts from.
func TestAmendLeavesSharedCommits(t *testing.T) {
	r := newTestRepo(t)
	origin := filepath.Join(t.TempDir(), "origin.git")
	r.git("init", "-q", "--bare", origin)
	r.git("remote", "add", "origin", origin)
	// On the base branch itself only the remote counts.
	if err := r.amend("Start anew"); err != nil {
		t.Fatal(err)
	}
	r.git("push", "-q", "-u", "origin", "main")
	refusedWith(t, r.amend("x"), protocol.CheckoutErrCommitShared, "origin/main")

	r.git("switch", "-q", "-c", "feature")
	r.write("a.txt", "a\n")
	r.commitAll("a")
	r.git("push", "-q", "origin", "HEAD:elsewhere")
	refusedWith(t, r.amend("x"), protocol.CheckoutErrCommitShared, "origin/elsewhere")

	r.write("a.txt", "b\n")
	r.commitAll("b")
	r.git("branch", "stack")
	if err := r.svc.Amend(r.ctx, protocol.CheckoutAmendRequest{Cwd: r.dir, Message: "x"}, "stack"); err == nil {
		t.Fatal("a commit of the base branch was amended")
	} else {
		refusedWith(t, err, protocol.CheckoutErrCommitShared, "stack")
	}
	if err := r.amend("c"); err != nil {
		t.Fatal(err)
	}
}

// TestAmendWaitsForAnOperation refuses while a merge waits, where git would end in its own words.
func TestAmendWaitsForAnOperation(t *testing.T) {
	r := newTestRepo(t)
	r.write("a.txt", "a\n")
	r.commitAll("a")
	r.git("switch", "-q", "-c", "feature")
	r.write("a.txt", "mine\n")
	r.commitAll("mine")
	r.git("switch", "-q", "main")
	r.write("a.txt", "theirs\n")
	r.commitAll("theirs")
	r.git("switch", "-q", "feature")
	if _, err := runGit(r.ctx, r.dir, "merge", "main"); err == nil {
		t.Fatal("the merge did not stop")
	}
	head := r.git("rev-parse", "HEAD")
	refusedWith(t, r.amend("x"), protocol.CheckoutErrUnfinished, "while a merge")
	if r.git("rev-parse", "HEAD") != head {
		t.Fatal("the commit changed")
	}
}
