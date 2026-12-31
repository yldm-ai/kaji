//go:build !js

package git

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// stops runs git in dir and fails unless git stops.
func (r *testRepo) stops(dir string, args ...string) {
	r.t.Helper()
	if out, err := runGitWith(r.ctx, dir, []string{"GIT_EDITOR=:"}, args...); err == nil {
		r.t.Fatalf("git %v did not stop: %s", args, out)
	}
}

func (r *testRepo) operate(dir string, action protocol.CheckoutOperationAction) protocol.CheckoutOperationResponse {
	r.t.Helper()
	return r.svc.Operate(r.ctx, protocol.CheckoutOperationRequest{Cwd: dir, Action: action})
}

// done runs action in dir, which has to succeed and leave no operation behind.
func (r *testRepo) done(dir string, action protocol.CheckoutOperationAction) protocol.CheckoutOperationResponse {
	r.t.Helper()
	resp := r.operate(dir, action)
	if !resp.Success || resp.Error != nil || resp.Waiting {
		r.t.Fatalf("%s: %+v, %+v", action, resp, resp.Error)
	}
	if op, err := unfinishedOperation(r.ctx, dir); err != nil || op != "" {
		r.t.Fatalf("after %s: %q waits, %v", action, op, err)
	}
	return resp
}

func (r *testRepo) refused(dir string, action protocol.CheckoutOperationAction, code protocol.CheckoutErrorCode, text string) protocol.CheckoutOperationResponse {
	r.t.Helper()
	resp := r.operate(dir, action)
	if resp.Success || resp.Error == nil || resp.Error.Code != code || !strings.Contains(resp.Error.Message, text) {
		r.t.Fatalf("%s: %+v, %+v; want %s with %q", action, resp, resp.Error, code, text)
	}
	return resp
}

// replayRepo has three commits on feat, of which the first and the third change app.txt, as main does. An editor that fails is configured, so that nothing passes which opens one.
func replayRepo(t *testing.T) *testRepo {
	r := newTestRepo(t)
	r.git("config", "core.editor", "false")
	r.git("checkout", "-q", "-b", "feat")
	r.write("app.txt", "first\n")
	r.git("commit", "-q", "-am", "feat: the first\n\nWhy the first is so.")
	r.write("two.txt", "two\n")
	r.commitAll("feat: the second")
	r.write("app.txt", "third\n")
	r.git("commit", "-q", "-am", "feat: the third")
	r.git("checkout", "-q", "main")
	r.write("app.txt", "main side\n")
	r.write("notes.txt", "notes\n")
	r.commitAll("main moves on")
	return r
}

func TestContinueRebase(t *testing.T) {
	r := replayRepo(t)
	r.git("checkout", "-q", "feat")
	r.stops(r.dir, "rebase", "main")

	if resp := r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "cannot go on while files are in conflict"); !slices.Equal(resp.Error.ConflictFiles, []string{"app.txt"}) || resp.Error.Operation != protocol.GitOperationRebase {
		t.Fatalf("refused with %+v", resp.Error)
	}
	r.write("app.txt", "main side, first\n")
	r.git("add", "app.txt")
	r.write("app.txt", "main side, first, edited once more\n")
	r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrNotAllowed, "not staged. Stage or discard them first: app.txt")
	r.git("add", "app.txt")

	resp := r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "stopped at the next conflict")
	if !strings.HasSuffix(resp.At, " feat: the third") || !strings.Contains(resp.Error.Message, resp.At) || !slices.Equal(resp.Error.ConflictFiles, []string{"app.txt"}) {
		t.Fatalf("the next conflict: %+v, %+v", resp, resp.Error)
	}
	if got := r.git("log", "-2", "--format=%B---"); got != "feat: the second\n---\nfeat: the first\n\nWhy the first is so.\n---" {
		t.Fatalf("messages: %q", got)
	}
	r.write("app.txt", "main side, third\n")
	r.git("add", "app.txt")
	r.done(r.dir, protocol.CheckoutOperationContinue)
	if got := r.git("rev-parse", "--abbrev-ref", "HEAD") + " " + r.git("rev-list", "--count", "main..HEAD"); got != "feat 3" {
		t.Fatalf("after the rebase: %s", got)
	}
	r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrNoOperation, "No merge, rebase or cherry-pick waits")
	r.refused(r.dir, protocol.CheckoutOperationAbort, protocol.CheckoutErrNoOperation, "No merge, rebase or cherry-pick waits")
}

// A commit of which nothing is left once its conflict is resolved is left out, whichever way git replays commits.
func TestContinueLeavesOutEmptySteps(t *testing.T) {
	for _, backend := range []string{"--merge", "--apply"} {
		t.Run("rebase "+backend, func(t *testing.T) {
			r := replayRepo(t)
			r.git("checkout", "-q", "feat")
			r.stops(r.dir, "rebase", backend, "main")
			r.git("checkout", "--ours", "app.txt")
			r.git("add", "app.txt")
			resp := r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "next conflict")
			if len(resp.Skipped) != 1 || !strings.HasSuffix(resp.Skipped[0], " feat: the first") {
				t.Fatalf("left out: %q", resp.Skipped)
			}
			r.git("checkout", "--ours", "app.txt")
			r.git("add", "app.txt")
			if resp := r.done(r.dir, protocol.CheckoutOperationContinue); len(resp.Skipped) != 1 {
				t.Fatalf("left out: %q", resp.Skipped)
			}
			if got := r.git("log", "--format=%s", "main..HEAD"); got != "feat: the second" {
				t.Fatalf("on the branch: %q", got)
			}
		})
	}
	t.Run("rebase --interactive", func(t *testing.T) {
		r := replayRepo(t)
		r.write("two.txt", "two\n")
		r.commitAll("the second is here already")
		r.git("checkout", "-q", "feat")
		r.stops(r.dir, "-c", "sequence.editor=:", "rebase", "-i", "--reapply-cherry-picks", "main")
		r.write("app.txt", "main side, first\n")
		r.git("add", "app.txt")
		if resp := r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "next conflict"); len(resp.Skipped) != 1 || !strings.HasSuffix(resp.Skipped[0], " feat: the second") {
			t.Fatalf("left out: %q", resp.Skipped)
		}
	})
	t.Run("cherry-pick", func(t *testing.T) {
		r := replayRepo(t)
		r.write("two.txt", "two\n")
		r.commitAll("the second is here already")
		r.stops(r.dir, "cherry-pick", "main~2..feat")
		r.git("checkout", "--ours", "app.txt")
		r.git("add", "app.txt")
		// The first ends empty, and so does the second, at which git stops without a conflict.
		resp := r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "next conflict")
		if len(resp.Skipped) != 2 || !strings.HasSuffix(resp.Skipped[1], " feat: the second") {
			t.Fatalf("left out: %q", resp.Skipped)
		}
		r.write("app.txt", "main side, third\n")
		r.git("add", "app.txt")
		r.done(r.dir, protocol.CheckoutOperationContinue)
		if got := r.git("log", "-1", "--format=%B"); got != "feat: the third" {
			t.Fatalf("picked with the message %q", got)
		}
	})
}

func TestContinueCherryPickAfterACommit(t *testing.T) {
	r := replayRepo(t)
	r.stops(r.dir, "cherry-pick", "main~1..feat")
	r.write("app.txt", "main side, first\n")
	r.git("add", "app.txt")
	if err := r.svc.Commit(r.ctx, r.dir, "picked by hand"); err != nil {
		t.Fatal(err)
	}
	r.write("notes.txt", "staged for later\n")
	r.git("add", "notes.txt")
	r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrNotAllowed, "Commit or unstage them first: notes.txt")
	r.git("reset", "-q", "--", "notes.txt")
	if resp := r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "next conflict"); len(resp.Skipped) != 0 {
		t.Fatalf("left out: %q", resp.Skipped)
	}
	// What was changed for something else survives the abort, which goes back to before the first pick.
	r.done(r.dir, protocol.CheckoutOperationAbort)
	if got := r.git("log", "-1", "--format=%s") + ", " + r.git("status", "--porcelain"); got != "main moves on, M notes.txt" || r.read("notes.txt") != "staged for later\n" {
		t.Fatalf("after the abort: %q, notes = %q", got, r.read("notes.txt"))
	}
}

func TestContinueMerge(t *testing.T) {
	r := divergedRepo(t, "feat", true)
	r.git("config", "core.editor", "false")
	r.write("notes.txt", "an edit beside the merge\n")
	r.stops(r.dir, "merge", "main")
	r.write("app.txt", "both sides\n")
	r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "cannot go on while files are in conflict")
	r.git("add", "app.txt")
	r.write("app.txt", "both sides, better\n")
	r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrNotAllowed, "first: app.txt")
	r.git("add", "app.txt")
	r.done(r.dir, protocol.CheckoutOperationContinue)
	if got := r.git("log", "-1", "--format=%B%P"); !strings.HasPrefix(got, "Merge branch 'main' into feat\n") || strings.Contains(got, "#") || len(strings.Fields(got[strings.LastIndex(got, "\n"):])) != 2 {
		t.Fatalf("the merge commit is %q", got)
	}
	if got := r.git("status", "--porcelain"); got != "M notes.txt" {
		t.Fatalf("left: %q", got)
	}
}

func TestContinueReportsTheHook(t *testing.T) {
	for _, op := range []protocol.GitOperation{protocol.GitOperationMerge, protocol.GitOperationRebase, protocol.GitOperationCherryPick} {
		t.Run(string(op), func(t *testing.T) {
			r := replayRepo(t)
			target, name := "feat~2", "pre-commit"
			if op == protocol.GitOperationRebase {
				// The only one that git runs for a commit it replays.
				name = "prepare-commit-msg"
				r.git("checkout", "-q", "-b", "side", "feat~2")
				target = "main"
			}
			r.stops(r.dir, string(op), target)
			r.write("app.txt", "resolved\n")
			r.git("add", "app.txt")
			hook := filepath.Join(r.dir, ".git", "hooks", name)
			if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'the tests fail: 3 of 12'\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			resp := r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrCommitHookFailed, "Commit hook failed")
			if !strings.HasPrefix(resp.Error.Output, "the tests fail: 3 of 12") {
				t.Fatalf("output = %q", resp.Error.Output)
			}
			if st := r.svc.LocalStatus(r.ctx, r.dir, ""); st.Operation != op || st.StagedCount != 1 {
				t.Fatalf("after the hook: %+v", st)
			}
			if err := os.Remove(hook); err != nil {
				t.Fatal(err)
			}
			r.done(r.dir, protocol.CheckoutOperationContinue)
		})
	}
}

// Whatever had changed before an operation is still there after its abort.
func TestAbortKeepsWhatWasThereBefore(t *testing.T) {
	t.Run("merge", func(t *testing.T) {
		r := divergedRepo(t, "feat", true)
		head := r.git("rev-parse", "HEAD")
		r.write("notes.txt", "an edit from before\n")
		r.stops(r.dir, "merge", "main")
		// Everything is staged after the resolution, the edit from before too, and one file is edited once more.
		r.write("app.txt", "both sides\n")
		r.git("add", "-A")
		r.write("app.txt", "both sides, better\n")
		resp := r.done(r.dir, protocol.CheckoutOperationAbort)
		if got := r.git("status", "--porcelain"); r.git("rev-parse", "HEAD") != head || got != "M notes.txt" || r.read("notes.txt") != "an edit from before\n" || r.read("app.txt") != "feat side\n" {
			t.Fatalf("after the abort: %q", got)
		}
		if _, err := os.Stat(filepath.Join(r.dir, "other.txt")); err == nil {
			t.Fatal("a file of the merge is left")
		}
		if got := r.git("show", resp.KeptRef+":app.txt"); got != "both sides, better" || !slices.Equal(resp.KeptFiles, []string{"app.txt"}) {
			t.Fatalf("kept %q of %q", got, resp.KeptFiles)
		}
	})
	t.Run("cherry-pick", func(t *testing.T) {
		r := divergedRepo(t, "feat", true)
		r.write("notes.txt", "an edit from before\n")
		r.stops(r.dir, "cherry-pick", "main")
		r.git("add", "-A")
		r.done(r.dir, protocol.CheckoutOperationAbort)
		if got := r.git("status", "--porcelain"); got != "M notes.txt" || r.read("app.txt") != "feat side\n" {
			t.Fatalf("after the abort: %q", got)
		}
	})
	t.Run("rebase", func(t *testing.T) {
		r := replayRepo(t)
		r.git("checkout", "-q", "feat")
		head := r.git("rev-parse", "HEAD")
		r.write("two.txt", "an edit from before\n")
		r.stops(r.dir, "rebase", "--autostash", "main")
		resp := r.done(r.dir, protocol.CheckoutOperationAbort)
		if got := r.git("status", "--porcelain"); r.git("rev-parse", "HEAD") != head || r.git("rev-parse", "--abbrev-ref", "HEAD") != "feat" || got != "M two.txt" || resp.KeptRef != "" || resp.StashKept {
			t.Fatalf("after the abort: %q, %+v", got, resp)
		}
		// An edit made for something else while the rebase waits would be reset with the rest.
		r.git("stash")
		r.git("stash", "drop")
		r.stops(r.dir, "rebase", "main")
		r.write("notes.txt", "meanwhile\n")
		resp = r.done(r.dir, protocol.CheckoutOperationAbort)
		if !slices.Equal(resp.KeptFiles, []string{"notes.txt"}) || r.git("show", resp.KeptRef+":notes.txt") != "meanwhile" {
			t.Fatalf("kept %+v", resp)
		}
	})
}

func TestStashThatNoLongerFitsIsNamed(t *testing.T) {
	r := replayRepo(t)
	r.git("checkout", "-q", "feat")
	r.write("app.txt", "third, edited\n")
	r.stops(r.dir, "rebase", "--autostash", "main")
	for range 2 {
		r.write("app.txt", "resolved "+r.git("rev-parse", "HEAD")+"\n")
		r.git("add", "app.txt")
		if resp := r.operate(r.dir, protocol.CheckoutOperationContinue); resp.Success != resp.StashKept {
			t.Fatalf("%+v, %+v", resp, resp.Error)
		}
	}
	if got := r.git("stash", "list"); !strings.Contains(got, "autostash") {
		t.Fatalf("stashes: %q", got)
	}
}

// A step whose resolution the user committed by hand is not left out.
func TestContinueRebaseAfterACommit(t *testing.T) {
	for _, backend := range []string{"--merge", "--apply"} {
		r := replayRepo(t)
		r.git("checkout", "-q", "feat")
		r.stops(r.dir, "rebase", backend, "main")
		r.write("app.txt", "main side, first\n")
		r.git("add", "app.txt")
		r.git("commit", "-q", "-m", "feat: the first, by hand")
		if resp := r.refused(r.dir, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "next conflict"); len(resp.Skipped) != 0 {
			t.Fatalf("%s left out: %q", backend, resp.Skipped)
		}
		if got := r.git("log", "--format=%s", "main..HEAD"); got != "feat: the second\nfeat: the first, by hand" {
			t.Fatalf("%s, on the branch: %q", backend, got)
		}
	}
}

// A step that git stops at without a conflict is no failure, and the rest still waits.
func TestContinueToAnEditStep(t *testing.T) {
	r := replayRepo(t)
	r.git("checkout", "-q", "feat")
	r.stops(r.dir, "-c", "sequence.editor=sed -i.bak -e '2s/^pick/edit/' -e '3d'", "rebase", "-i", "main")
	r.write("app.txt", "main side, first\n")
	r.git("add", "app.txt")
	resp := r.operate(r.dir, protocol.CheckoutOperationContinue)
	if !resp.Success || !resp.Waiting || !strings.HasSuffix(resp.At, " feat: the second") {
		t.Fatalf("%+v, %+v", resp, resp.Error)
	}
	r.done(r.dir, protocol.CheckoutOperationContinue)
}

// The operation that the user saw is meant, in the worktree the user is in.
func TestOperateTakesOnlyTheOperationMeant(t *testing.T) {
	r := replayRepo(t)
	wt := filepath.Join(r.root, "wt")
	r.git("worktree", "add", "-q", wt, "feat")
	r.stops(wt, "rebase", "main")
	r.stops(r.dir, "merge", "feat")
	if resp := r.svc.Operate(r.ctx, protocol.CheckoutOperationRequest{Cwd: r.dir, Action: protocol.CheckoutOperationAbort, Operation: protocol.GitOperationRebase}); resp.Error == nil || resp.Error.Code != protocol.CheckoutErrNoOperation {
		t.Fatalf("%+v", resp.Error)
	}
	sub := filepath.Join(wt, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	r.writeIn(wt, "app.txt", "main side, first\n")
	r.gitIn(wt, "add", "app.txt")
	r.refused(sub, protocol.CheckoutOperationContinue, protocol.CheckoutErrMergeConflict, "next conflict")
	r.done(sub, protocol.CheckoutOperationAbort)
	if got := r.gitIn(wt, "rev-parse", "--abbrev-ref", "HEAD"); got != "feat" {
		t.Fatalf("the worktree is on %q", got)
	}
	if op, _ := unfinishedOperation(r.ctx, r.dir); op != "merge" {
		t.Fatalf("in the main checkout waits %q", op)
	}
	r.done(r.dir, protocol.CheckoutOperationAbort)

	r.stops(r.dir, "revert", "--no-edit", "HEAD~0", "feat")
	r.refused(r.dir, protocol.CheckoutOperationAbort, protocol.CheckoutErrNotAllowed, "A revert waits")
}
