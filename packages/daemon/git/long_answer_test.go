//go:build !js

package git

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/gitbin"
)

func setLimit(t *testing.T, limit *int, to int) {
	t.Helper()
	old := *limit
	*limit = to
	t.Cleanup(func() { *limit = old })
}

// A list that is too long to read must never pass for an empty one where something is deleted or reset.
func TestLongAnswerIsNotNothingFound(t *testing.T) {
	r := newRemoteRepo(t)
	tree, _ := r.branchOff("feat", "main")
	for i := range 40 {
		r.writeIn(tree, fmt.Sprintf("notes-%02d-%s.txt", i, strings.Repeat("n", 60)), "x\n")
	}
	setLimit(t, &maxGitAnswer, 2000)
	long := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, gitbin.ErrLongAnswer) {
			t.Errorf("%s says %v", what, err)
		}
	}
	_, err := r.svc.UnsavedWork(r.ctx, tree, r.dir)
	long("unsaved work", err)
	_, err = r.svc.WorktreeDirty(r.ctx, tree, r.dir)
	long("the check before a worktree is removed", err)
	_, err = r.svc.LosesChanges(r.ctx, tree, r.dir)
	long("the check for changes", err)
	_, err = r.svc.SwarmBase(r.ctx, tree)
	long("the base of a swarm", err)
	_, err = r.svc.PrepareRestack(r.ctx, tree, "main", time.Now())
	long("a restack", err)
	if err == nil || !strings.Contains(err.Error(), "the answer is too long: more than 2.0 KB") {
		t.Errorf("the message is %v", err)
	}
	if err := r.svc.RemoveWorktree(r.ctx, r.dir, tree, false); err == nil {
		t.Error("the worktree is removed")
	}
	if _, err := os.Stat(filepath.Join(tree, "notes-00-"+strings.Repeat("n", 60)+".txt")); err != nil {
		t.Error(err)
	}
}

func TestResetRestackNeedsAnAnswer(t *testing.T) {
	r := newRemoteRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.write("a.txt", "a\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "a")
	restack, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for i := range 40 {
		names = append(names, fmt.Sprintf("edited-%02d-%s.txt", i, strings.Repeat("e", 60)))
		r.write(names[i], "x\n")
	}
	r.git("add", "-A")
	setLimit(t, &maxGitAnswer, 2000)
	if err := r.svc.ResetRestack(r.ctx, restack); !errors.Is(err, gitbin.ErrLongAnswer) {
		t.Fatalf("the reset says %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, names[0])); err != nil {
		t.Error(err)
	}
}

func TestLongPatchIsNamed(t *testing.T) {
	r := newRemoteRepo(t)
	r.write("big.txt", strings.Repeat("a line of a big file\n", 500))
	r.git("add", "-A")
	setLimit(t, &maxGitAnswer, 2000)
	d, err := r.svc.PendingCommitDiff(r.ctx, r.dir)
	if err != nil || len(d.Files) != 1 || d.Files[0].Path != "big.txt" || d.Files[0].Additions != 500 || d.Patch != longPatch {
		t.Errorf("the changes are %+v, %v", d, err)
	}
}

func TestLongAnswerOfAForge(t *testing.T) {
	fakeGHScript(t, `echo "a notice" >&2; i=0; while [ $i -lt 300 ]; do echo '[{"number":1}]'; i=$((i+1)); done`)
	setLimit(t, &maxForgeAnswer, 2000)
	r := newRemoteRepo(t)
	_, prs := r.svc.ListGitHubPRs(r.ctx, r.dir, "open")
	_, issues := r.svc.ListGitHubIssues(r.ctx, r.dir, "open", 10)
	_, cli := runForgeCLI(r.ctx, r.dir, "gh", "api", "x")
	_, gh := runGH(r.ctx, r.dir, "api", "x")
	_, timed := runGHTimeout(r.ctx, r.dir, 10*time.Second, "api", "x")
	for name, err := range map[string]error{"pull requests": prs, "issues": issues, "a forge's command": cli, "gh": gh, "gh with a time limit": timed} {
		if err == nil || !strings.Contains(err.Error(), "the answer is too long: more than 2.0 KB") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
