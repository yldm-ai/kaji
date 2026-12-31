//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The fake gh answers only once a second workspace asks too, so workspaces read one after another get no pull request.
func TestReadCheckoutsAtOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	bin, met := t.TempDir(), t.TempDir()
	script := strings.ReplaceAll(`#!/bin/sh
[ "$1 $2" = "pr view" ] || exit 1
: > "MET/$$"
n=0
while [ "$(ls "MET" | wc -l)" -lt 2 ]; do
  n=$((n+1)); [ $n -gt 60 ] && exit 1
  sleep 0.05
done
printf '{"number":9,"title":"%s","state":"OPEN","headRefName":"x","baseRefName":"main"}' "$(basename "$PWD")"
`, "MET", met)
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := t.TempDir()
	var list []protocol.Workspace
	for i := range 2 {
		name := fmt.Sprintf("task-%d", i)
		dir := filepath.Join(root, name)
		for _, args := range [][]string{{"init", "-q", "-b", name, dir}, {"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@kaji.local", "commit", "-q", "--allow-empty", "-m", "initial"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %s (%v)", args, out, err)
			}
		}
		list = append(list, protocol.Workspace{ID: name, Cwd: dir, BaseBranch: "main"})
	}
	(&Daemon{git: git.NewService()}).readCheckouts(context.Background(), list)
	for _, w := range list {
		st := w.CheckoutStatus
		if st == nil || st.Branch != w.ID || st.PullRequest == nil || st.PullRequest.Title != w.ID {
			t.Errorf("%s: %+v", w.ID, st)
		}
	}
}

// A forge that does not answer must not hold up the list, which the client stops waiting for after 15 seconds.
func TestReadCheckoutsDoNotWaitForTheForge(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo := initRepo(t)
	if out, err := exec.Command("git", "-C", repo, "checkout", "-q", "-b", "feat").CombinedOutput(); err != nil {
		t.Fatalf("%s (%v)", out, err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var list []protocol.Workspace
	for i := range 3 * checkoutReads {
		dir := filepath.Join(t.TempDir(), fmt.Sprintf("task-%d", i))
		if out, err := exec.Command("git", "-C", repo, "worktree", "add", "-q", "-b", filepath.Base(dir), dir).CombinedOutput(); err != nil {
			t.Fatalf("%s (%v)", out, err)
		}
		list = append(list, protocol.Workspace{ID: filepath.Base(dir), Cwd: dir, BaseBranch: "main"})
	}
	d := &Daemon{git: git.NewService()}
	for round, most := range []time.Duration{checkoutForgeWait + 5*time.Second, 5 * time.Second} {
		began := time.Now()
		d.readCheckouts(context.Background(), list)
		if took := time.Since(began); took > most {
			t.Errorf("list %d took %s", round+1, took)
		}
		for i, w := range list {
			if w.CheckoutStatus == nil || w.CheckoutStatus.Branch != w.ID {
				t.Fatalf("list %d: %s: %+v", round+1, w.ID, w.CheckoutStatus)
			}
			list[i].CheckoutStatus = nil
		}
	}
}

// At most checkoutReads roots are read at once, and the ones still waiting give up when the daemon stops.
func TestWatcherReadsStopWithTheDaemon(t *testing.T) {
	w, err := newWorkspaceWatcher(git.NewService(), func(string, protocol.CheckoutStatus) { t.Error("reported after the watcher was closed") })
	if err != nil {
		t.Fatal(err)
	}
	for range checkoutReads {
		w.reads <- struct{}{}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.refresh(t.TempDir())
	}()
	select {
	case <-done:
		t.Fatal("a read did not wait for its turn")
	case <-time.After(100 * time.Millisecond):
	}
	w.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a waiting read outlived the watcher")
	}
}

// A status read that git could not finish says less than there is, so the last report and what a list already carries both stand.
func TestUnfinishedStatusIsNotReported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the slow git is a shell script")
	}
	repo := initRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	slow := filepath.Join(bin, "slow")
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in *"status --porcelain"*) [ -e "%s" ] && exec sleep 30 ;; esac
exec "%s" "$@"
`, slow, real)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	var reports []protocol.CheckoutStatus
	w, err := newWorkspaceWatcher(git.NewService(), func(_ string, st protocol.CheckoutStatus) { reports = append(reports, st) })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.refresh(repo)
	if len(reports) != 1 || !reports[0].Dirty {
		t.Fatalf("the first read reported %+v", reports)
	}

	if err := os.WriteFile(slow, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w.readTimeout = 2 * time.Second
	w.entries[repo] = true
	w.refresh(repo)
	if len(reports) != 1 {
		t.Fatalf("a read that was cut off reported %+v", reports[1])
	}
	list := []protocol.Workspace{{ID: "w", Cwd: repo, CheckoutStatus: &reports[0]}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	(&Daemon{git: git.NewService()}).readCheckouts(ctx, list)
	if !list[0].CheckoutStatus.Dirty {
		t.Fatalf("a list read that was cut off says %+v", *list[0].CheckoutStatus)
	}

	// The file that came meanwhile is still reported once git answers, though the status is the same.
	if err := os.Remove(slow); err != nil {
		t.Fatal(err)
	}
	w.readTimeout = watchReadTimeout
	w.refresh(repo)
	if len(reports) != 2 || !reports[1].Dirty {
		t.Fatalf("after git answered again: %+v", reports)
	}
}

// A workspace based on another branch than the default one is compared with its own base, also when a change on disk is what made the daemon read it.
func TestWatcherReadsAgainstTheBaseOfTheWorkspace(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "start"}, {"branch", "develop"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	w, err := newWorkspaceWatcher(git.NewService(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if st, err := w.read(repo); err != nil || st.BaseBranch != "main" {
		t.Fatalf("without a workspace: %q, %v", st.BaseBranch, err)
	}
	w.SetBaseOf(func(string) string { return "develop" })
	if st, err := w.read(repo); err != nil || st.BaseBranch != "develop" {
		t.Fatalf("of a workspace on develop: %q, %v", st.BaseBranch, err)
	}
}

// Nobody has opened a workspace that a command, a bot or an arena made, and its row must still say what changed in it.
func TestChangesInANewWorkspaceAreReportedBeforeItIsOpened(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "start"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	reports := make(chan protocol.CheckoutStatus, 64)
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientID: "new-workspace"}, client.EventHandlers{
		OnCheckoutStatus: func(_ string, status protocol.CheckoutStatus) {
			select {
			case reports <- status:
			default:
			}
		},
	})
	if _, err := cl.SubscribeSessionEvents(ctx, []string{protocol.MsgCheckoutStatusEvent}); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "lane", CreateWorktree: true, BranchName: "lane"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Workspace.Cwd == repo {
		t.Fatalf("no worktree of its own: %+v", res.Workspace)
	}
	if err := os.WriteFile(filepath.Join(res.Workspace.Cwd, "note.txt"), []byte("note\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wait := time.After(20 * time.Second)
	for {
		select {
		case status := <-reports:
			if status.Dirty {
				return
			}
		case <-wait:
			t.Fatal("no client heard of the new file")
		}
	}
}

// A computer on which one read takes seconds must not spend its time on the polls of a few large workspaces.
func TestSlowReadsAreMadeLessOften(t *testing.T) {
	for _, c := range []struct {
		degraded bool
		took     time.Duration
		want     time.Duration
	}{
		{true, 0, watchDegradedPoll},
		{true, 50 * time.Millisecond, watchDegradedPoll},
		{true, 2 * time.Second, 40 * time.Second},
		{true, 15 * time.Second, watchSlowRescan},
		{false, 50 * time.Millisecond, watchHealthyRescan},
		{false, 2 * time.Second, 40 * time.Second},
	} {
		if got := (&watchedRoot{degraded: c.degraded, readTook: c.took}).rescanAfter(); got != c.want {
			t.Errorf("degraded %v, a read of %s: again after %s, want %s", c.degraded, c.took, got, c.want)
		}
	}
	if got := (&watchedRoot{rescan: watchTreeRescan}).rescanAfter(); got != watchTreeRescan {
		t.Errorf("a tree that the system watches: again after %s, want %s", got, watchTreeRescan)
	}
	if got := (&watchedRoot{rescan: watchTreeRescan, degraded: true}).rescanAfter(); got != watchDegradedPoll {
		t.Errorf("a tree whose watch failed: again after %s, want %s", got, watchDegradedPoll)
	}

	root := t.TempDir()
	wr := &watchedRoot{root: root}
	w := &workspaceWatcher{git: git.NewService(), roots: map[string]*watchedRoot{root: wr}, reads: make(chan struct{}, 1), readTimeout: watchReadTimeout, stop: make(chan struct{})}
	if _, err := w.read(root); err != nil || wr.readTook <= 0 {
		t.Fatalf("a read noted %s, %v", wr.readTook, err)
	}
}

// One slow read, such as one that waits for the forge, must not keep a workspace without watches unread for a minute when the next read is quick again.
func TestAQuickReadBringsTheNextOneForward(t *testing.T) {
	root := t.TempDir()
	wr := &watchedRoot{root: root, degraded: true, readTook: 3 * time.Second}
	w := &workspaceWatcher{git: git.NewService(), roots: map[string]*watchedRoot{root: wr}, reads: make(chan struct{}, 1), readTimeout: watchReadTimeout, stop: make(chan struct{})}
	read := func() {
		t.Helper()
		if _, err := w.read(root); err != nil {
			t.Fatal(err)
		}
	}

	wr.nextRefresh = time.Now().Add(wr.rescanAfter())
	read()
	if most := max(watchDegradedPoll, wr.readTook*watchReadShare); time.Until(wr.nextRefresh) > most {
		t.Errorf("after a read of %s the next one is in %s, want %s at most", wr.readTook, time.Until(wr.nextRefresh), most)
	}

	soon := time.Now().Add(time.Second)
	wr.nextRefresh = soon
	read()
	if !wr.nextRefresh.Equal(soon) {
		t.Errorf("a read put off the next one by %s", wr.nextRefresh.Sub(soon))
	}
}

// countingGit puts a git on the PATH that notes its arguments, and returns what was asked since the last call.
func countingGit(t *testing.T) (asked func() []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the counting git is a shell script")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	if err := os.WriteFile(filepath.Join(bin, "git"), fmt.Appendf(nil, "#!/bin/sh\necho \"$*\" >> '%s'\nexec '%s' \"$@\"\n", log, real), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		b, _ := os.ReadFile(log)
		_ = os.Remove(log)
		return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' })
	}
}

// The app lists the workspaces of other computers every few seconds. Those in which nothing happened must not start git each time, and those in which something did must not be told as they were.
func TestListOfUnchangedWorkspacesStartsNoGit(t *testing.T) {
	started := time.Now()
	repo := initRepo(t)
	runGitCmd(t, repo, "remote", "add", "origin", "https://example.com/a/b.git")
	asked := countingGit(t)
	var rec statusRecorder
	d := &Daemon{git: git.NewService()}
	w, err := newWorkspaceWatcher(d.git, rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	d.watcher = w
	list := func() protocol.CheckoutStatus {
		t.Helper()
		ws := []protocol.Workspace{{ID: "w", Cwd: repo}}
		d.readCheckouts(t.Context(), ws)
		if ws[0].CheckoutStatus == nil {
			t.Fatal("no status")
		}
		return *ws[0].CheckoutStatus
	}
	settled := func() {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if _, ok := w.Unchanged(repo, ""); ok {
				return
			}
		}
		t.Fatal("the watcher never knew the status")
	}

	if st := list(); st.Dirty || !st.HasOrigin {
		t.Fatalf("a workspace that is not watched: %+v", st)
	}
	w.Watch(repo)
	waitForCanary(t, w, repo)
	if w.opensFiles {
		t.Skip("the watch of this computer opens files")
	}
	settled()
	asked()
	listed := time.Now()
	var read time.Time
	for range 3 {
		st := list()
		if st.Dirty || !st.HasOrigin || st.Cwd != repo {
			t.Fatalf("an unchanged workspace: %+v", st)
		}
		// An app keeps the newest status by the time at which it was read, and nothing is older than one without a time.
		if st.UpdatedAt.Before(started) || st.UpdatedAt.After(listed) || !read.IsZero() && !st.UpdatedAt.Equal(read) {
			t.Fatalf("the status says that it was read at %v, between %v and %v", st.UpdatedAt, started, listed)
		}
		read = st.UpdatedAt
	}
	if got := asked(); len(got) != 0 {
		t.Errorf("three lists of an unchanged workspace ran %q", got)
	}

	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, repo, func(st protocol.CheckoutStatus) bool { return st.Dirty })
	settled()
	if st := list(); st.Untracked != 1 || !st.UpdatedAt.After(read) {
		t.Errorf("after a new file: %+v", st)
	}
	// Without waiting for the watcher.
	runGitCmd(t, repo, "add", ".")
	if st := list(); st.StagedCount != 1 {
		t.Errorf("right after git add: %+v", st)
	}
	runGitCmd(t, repo, "commit", "-qm", "second")
	if st := list(); st.Dirty {
		t.Errorf("right after a commit: %+v", st)
	}

	if _, ok := w.Unchanged(repo, "develop"); ok {
		t.Error("a status against another base was taken")
	}
}

// A push or fetch in a linked worktree moves a remote branch in the folder of the main checkout, maybe in a folder that did not exist before or is called like a build.
func TestWatcherSeesRemoteBranchesMove(t *testing.T) {
	repo := initRepo(t)
	runGitCmd(t, repo, "remote", "add", "origin", "https://example.com/a/b.git")
	runGitCmd(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	tree := filepath.Join(t.TempDir(), "task")
	runGitCmd(t, repo, "worktree", "add", "-q", "-b", "build/x", tree)
	var rec statusRecorder
	w, err := newWorkspaceWatcher(git.NewService(), rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(tree)
	waitForCanary(t, w, tree)
	if w.opensFiles {
		t.Skip("the watch of this computer opens files")
	}
	push := func() { runGitCmd(t, repo, "update-ref", "refs/remotes/origin/build/x", "refs/heads/build/x") }
	push()
	runGitCmd(t, tree, "branch", "-q", "--set-upstream-to=origin/build/x")
	rec.waitFor(t, tree, func(st protocol.CheckoutStatus) bool { return st.Upstream != "" && st.Ahead == 0 })
	runGitCmd(t, tree, "commit", "-q", "--allow-empty", "-m", "work")
	rec.waitFor(t, tree, func(st protocol.CheckoutStatus) bool { return st.Ahead == 1 })
	rec.mu.Lock()
	rec.got = nil
	rec.mu.Unlock()
	push()
	rec.waitFor(t, tree, func(st protocol.CheckoutStatus) bool { return st.Upstream != "" && st.Ahead == 0 })
}
