//go:build !js

package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
)

// TestWorkHereSaysWhatAWorkerLeft keeps a lead from looking on a branch for work that was never committed.
func TestWorkHereSaysWhatAWorkerLeft(t *testing.T) {
	m, _, _ := newOrchestrationManager(t)
	lead := createChild(t, m, "", "Lead")
	repo := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte("work\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "--quiet", "-b", "main")
	run("commit", "--quiet", "--allow-empty", "-m", "base")
	sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID, BaseSHA: run("rev-parse", "HEAD")}, []store.SwarmTask{{Title: "a", Prompt: "work"}})
	if err != nil {
		t.Fatal(err)
	}
	run("switch", "--quiet", "-c", "kaji/a")
	sub := store.FinishSubscription{GroupID: sw.ID, Branch: "kaji/a"}
	expect := func(want string) {
		t.Helper()
		if got := m.workHere(sub, repo); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	none, there := "It made no commits on branch kaji/a of your repository.", "Its work is on branch kaji/a of your repository."
	expect(none)
	// A link to a shared folder of the main checkout is no work.
	if err := os.Symlink(t.TempDir(), filepath.Join(repo, "node_modules")); err != nil {
		t.Fatal(err)
	}
	expect(none)
	write("a.txt")
	write("b.txt")
	expect(none + " It left 2 uncommitted files in its worktree " + repo + ".")
	run("add", "a.txt")
	run("commit", "--quiet", "-m", "a")
	expect(there + " It left 1 uncommitted files in its worktree " + repo + ".")
	run("add", "b.txt")
	run("commit", "--quiet", "-m", "b")
	expect(there)
	// Without an answer from Git the branch is all there is to say.
	if got := m.workHere(sub, filepath.Join(repo, "gone")); got != there {
		t.Errorf("without a worktree: %s", got)
	}
}
