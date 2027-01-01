//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// mirrorFixture is a laptop daemon linked to a build server daemon whose workspace has an unpushed commit, a tracked edit, a new file and an ignored secret, and a clean laptop checkout of the same origin.
type mirrorFixture struct {
	laptop, build *Daemon
	cli           *client.Client
	host          protocol.ConnectedHost
	wsID          string
	source        string
	checkout      string
	laptopHome    string
}

func newMirrorFixture(t *testing.T, ctx context.Context) mirrorFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	var f mirrorFixture
	origin := filepath.Join(home, "remotes", "billing-api.git")
	if err := os.MkdirAll(filepath.Dir(origin), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, home, "init", "--quiet", "--bare", "-b", "main", origin)
	f.source = filepath.Join(home, "build", "billing-api")
	gitT(t, home, "clone", "--quiet", origin, f.source)
	gitT(t, f.source, "config", "user.email", "test@kaji.dev")
	gitT(t, f.source, "config", "user.name", "Kaji Test")
	writeT(t, f.source, "invoice.go", "package billing\n")
	writeT(t, f.source, ".gitignore", ".env\n")
	gitT(t, f.source, "add", ".")
	gitT(t, f.source, "commit", "--quiet", "-m", "initial")
	gitT(t, f.source, "push", "--quiet", "origin", "main")
	f.checkout = filepath.Join(home, "laptop", "billing-api")
	gitT(t, home, "clone", "--quiet", origin, f.checkout)

	gitT(t, f.source, "switch", "--quiet", "-c", "feature/retry-invoices")
	writeT(t, f.source, "retry.go", "package billing\n\nfunc Retry() {}\n")
	gitT(t, f.source, "add", ".")
	gitT(t, f.source, "commit", "--quiet", "-m", "retry failed invoices")
	writeT(t, f.source, "invoice.go", "package billing\n\nconst MaxRetries = 3\n")
	writeT(t, f.source, "NOTES.md", "retry with backoff\n")
	writeT(t, f.source, ".env", "STRIPE_KEY=secret\n")

	f.build = startTestDaemon(t, t.TempDir())
	f.laptopHome = t.TempDir()
	f.laptop = startTestDaemon(t, f.laptopHome)
	buildCli := dialTestClient(t, ctx, client.Options{URL: f.build.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	proj, err := buildCli.CreateProject(ctx, protocol.CreateProjectRequest{Path: f.source})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := buildCli.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Cwd: f.source, Title: "Retry failed invoices"})
	if err != nil {
		t.Fatal(err)
	}
	f.wsID = ws.Workspace.ID

	f.cli = dialTestClient(t, ctx, client.Options{URL: f.laptop.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	f.host, err = f.cli.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: f.build.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "host link online", func() bool {
		_, _, err := f.laptop.conn.links.Client(f.host.ID)
		return err == nil
	})
	return f
}

func writeT(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readT(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return string(b)
}

func (f mirrorFixture) mirror(t *testing.T, ctx context.Context, id string) protocol.MirrorSnapshot {
	t.Helper()
	list, err := f.cli.ListMirrors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		if m.ID == id {
			return m
		}
	}
	return protocol.MirrorSnapshot{}
}

func TestWorkspaceMirrorOnceReproducesWorkspaceAndRestores(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)

	// Without a folder the mirror goes into the local project with the same remote, and there is none yet.
	if _, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{SourceHostID: f.host.ID, WorkspaceID: f.wsID, DryRun: true}); err == nil || !strings.Contains(err.Error(), "no local project") {
		t.Fatalf("dry run without a project: %v", err)
	}
	if _, err := f.cli.CreateProject(ctx, protocol.CreateProjectRequest{Path: f.checkout}); err != nil {
		t.Fatal(err)
	}
	dry, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{WorkspaceID: f.wsID, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if real, _ := filepath.EvalSymlinks(f.checkout); dry.TargetDir != real || dry.MirrorBranch != "kaji-mirror/feature/retry-invoices" || dry.OriginalBranch != "main" || dry.SourceHostName != "Build Server" {
		t.Fatalf("dry run = %+v", dry)
	}
	if list, _ := f.cli.ListMirrors(ctx); len(list) != 0 {
		t.Fatalf("a dry run started a mirror: %+v", list)
	}

	snap, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{SourceHostID: "Build Server", WorkspaceID: f.wsID, TargetDir: f.checkout, Mode: protocol.MirrorModeOnce})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "mirror applied", func() bool { return f.mirror(t, ctx, snap.ID).State == protocol.MirrorApplied })
	m := f.mirror(t, ctx, snap.ID)
	if head := gitT(t, f.checkout, "rev-parse", "HEAD"); head != gitT(t, f.source, "rev-parse", "HEAD") || m.HeadSHA != head {
		t.Fatalf("checkout HEAD %s, mirror %+v", head, m)
	}
	if branch := gitT(t, f.checkout, "branch", "--show-current"); branch != "kaji-mirror/feature/retry-invoices" {
		t.Fatalf("checkout branch %q", branch)
	}
	if got := readT(t, f.checkout, "invoice.go"); got != "package billing\n\nconst MaxRetries = 3\n" {
		t.Fatalf("tracked edit %q", got)
	}
	if got := readT(t, f.checkout, "NOTES.md"); got != "retry with backoff\n" {
		t.Fatalf("untracked file %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.checkout, ".env")); !os.IsNotExist(err) {
		t.Fatalf("the ignored secret was mirrored: %v", err)
	}
	if gitT(t, f.checkout, "rev-parse", "--verify", "main") == "" {
		t.Fatal("the user's branch is gone")
	}

	// A second mirror into the same checkout is refused.
	if _, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{WorkspaceID: f.wsID, TargetDir: f.checkout}); err == nil {
		t.Fatal("a second mirror into the same checkout started")
	}

	if err := f.cli.StopMirror(ctx, snap.ID, true); err != nil {
		t.Fatal(err)
	}
	if branch := gitT(t, f.checkout, "branch", "--show-current"); branch != "main" {
		t.Fatalf("restored branch %q", branch)
	}
	if st := gitT(t, f.checkout, "status", "--porcelain"); st != "" {
		t.Fatalf("restored checkout is not clean: %q", st)
	}
	if list, _ := f.cli.ListMirrors(ctx); len(list) != 0 {
		t.Fatalf("stopped mirror still listed: %+v", list)
	}
}

func TestWorkspaceMirrorRefusesDirtyCheckout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)
	writeT(t, f.checkout, "scratch.txt", "my notes\n")
	_, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{WorkspaceID: f.wsID, TargetDir: f.checkout})
	if err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("dirty checkout: %v", err)
	}
	other := filepath.Join(t.TempDir(), "other")
	gitT(t, filepath.Dir(other), "init", "--quiet", other)
	if _, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{WorkspaceID: f.wsID, TargetDir: other}); err == nil || !strings.Contains(err.Error(), "another repository") {
		t.Fatalf("checkout of another repository: %v", err)
	}
	if got := readT(t, f.checkout, "scratch.txt"); got != "my notes\n" {
		t.Fatalf("the refused checkout changed: %q", got)
	}
}

func TestWorkspaceMirrorLiveFollowsAndPausesOnLocalEdits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)
	snap, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{SourceHostID: f.host.ID, WorkspaceID: f.wsID, TargetDir: f.checkout})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "first apply", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorLive && m.AppliedAt != nil
	})

	// A new commit on the build server reaches the checkout.
	gitT(t, f.source, "add", "-A")
	gitT(t, f.source, "commit", "--quiet", "-m", "cap retries")
	head := gitT(t, f.source, "rev-parse", "HEAD")
	waitFor(t, 30*time.Second, "new commit mirrored", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.HeadSHA == head && m.State == protocol.MirrorLive && gitT(t, f.checkout, "rev-parse", "HEAD") == head
	})
	if st := gitT(t, f.checkout, "status", "--porcelain"); st != "" {
		t.Fatalf("committed work left changes behind: %q", st)
	}

	// So does an uncommitted edit.
	writeT(t, f.source, "retry.go", "package billing\n\nfunc Retry() { backoff() }\n")
	waitFor(t, 30*time.Second, "uncommitted edit mirrored", func() bool {
		return readT(t, f.checkout, "retry.go") == "package billing\n\nfunc Retry() { backoff() }\n" && f.mirror(t, ctx, snap.ID).State == protocol.MirrorLive
	})

	// An edit in the checkout pauses the mirror at the next change instead of being overwritten.
	writeT(t, f.checkout, "LOCAL.md", "debugging notes\n")
	writeT(t, f.source, "retry.go", "package billing\n\nfunc Retry() { backoff(); log() }\n")
	waitFor(t, 30*time.Second, "paused over local changes", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorPaused && m.PauseReason == protocol.MirrorPauseLocalChanges
	})
	if got := readT(t, f.checkout, "LOCAL.md"); got != "debugging notes\n" {
		t.Fatalf("local edit lost: %q", got)
	}
	if got := readT(t, f.checkout, "retry.go"); got != "package billing\n\nfunc Retry() { backoff() }\n" {
		t.Fatalf("paused mirror overwrote the checkout: %q", got)
	}
	if _, err := f.cli.PauseMirror(ctx, snap.ID, false); err == nil {
		t.Fatal("resumed over local changes")
	}
	if err := f.cli.StopMirror(ctx, snap.ID, true); err == nil {
		t.Fatal("restored over local changes")
	}

	// Removing the local edit lets the mirror resume and catch up.
	if err := os.Remove(filepath.Join(f.checkout, "LOCAL.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cli.PauseMirror(ctx, snap.ID, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "resumed mirror caught up", func() bool {
		return readT(t, f.checkout, "retry.go") == "package billing\n\nfunc Retry() { backoff(); log() }\n" && f.mirror(t, ctx, snap.ID).State == protocol.MirrorLive
	})

	if err := f.cli.StopMirror(ctx, snap.ID, true); err != nil {
		t.Fatal(err)
	}
	if branch := gitT(t, f.checkout, "branch", "--show-current"); branch != "main" {
		t.Fatalf("restored branch %q", branch)
	}
	if _, err := os.Stat(filepath.Join(f.checkout, "NOTES.md")); !os.IsNotExist(err) {
		t.Fatalf("restore kept mirrored files: %v", err)
	}
}

// The checkout has an ignored file of the user's, and then the source commits one with the same name.
func TestWorkspaceMirrorPausesOverAnIgnoredFileOfTheUser(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)
	writeT(t, f.checkout, ".env", "STRIPE_KEY=mine\n")
	snap, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{SourceHostID: f.host.ID, WorkspaceID: f.wsID, TargetDir: f.checkout})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "first apply", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorLive && m.AppliedAt != nil
	})
	gitT(t, f.source, "add", "--force", ".env")
	gitT(t, f.source, "commit", "--quiet", "-m", "add the settings")
	head := gitT(t, f.source, "rev-parse", "HEAD")
	waitFor(t, 30*time.Second, "paused over the file", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorPaused && m.PauseReason == protocol.MirrorPauseFailed && strings.HasPrefix(m.Error, ".env is a file of your own")
	})
	if got := readT(t, f.checkout, ".env"); got != "STRIPE_KEY=mine\n" {
		t.Fatalf("the user's file is %q", got)
	}
	if err := os.Rename(filepath.Join(f.checkout, ".env"), filepath.Join(t.TempDir(), "env")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cli.PauseMirror(ctx, snap.ID, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "resumed mirror caught up", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorLive && m.HeadSHA == head && readT(t, f.checkout, ".env") == "STRIPE_KEY=secret\n"
	})
}

func TestWorkspaceMirrorPausesWhileSourceOffline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)
	snap, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{WorkspaceID: f.wsID, TargetDir: f.checkout})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "first apply", func() bool { return f.mirror(t, ctx, snap.ID).State == protocol.MirrorLive })
	f.build.Close()
	waitFor(t, 15*time.Second, "paused while offline", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorPaused && m.PauseReason == protocol.MirrorPauseSourceOffline
	})
}

func TestWorkspaceMirrorResumesAfterDaemonRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)
	snap, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{WorkspaceID: f.wsID, TargetDir: f.checkout})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "first apply", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorLive && m.AppliedAt != nil
	})

	// The session keeps working while the laptop daemon is down; the restarted daemon loads the mirror, relinks the host and catches up.
	f.laptop.Close()
	writeT(t, f.source, "retry.go", "package billing\n\nfunc Retry() { jitter() }\n")
	f.laptop = startTestDaemon(t, f.laptopHome)
	f.cli = dialTestClient(t, ctx, client.Options{URL: f.laptop.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	waitFor(t, 30*time.Second, "restarted mirror caught up", func() bool {
		return readT(t, f.checkout, "retry.go") == "package billing\n\nfunc Retry() { jitter() }\n" && f.mirror(t, ctx, snap.ID).State == protocol.MirrorLive
	})

	// It follows live again, so the source subscription came back with the link.
	writeT(t, f.source, "NOTES.md", "retry with jitter\n")
	waitFor(t, 30*time.Second, "edit after restart mirrored", func() bool {
		return readT(t, f.checkout, "NOTES.md") == "retry with jitter\n"
	})
}

func TestWorkspaceMirrorKeepsCommitsOnItsBranch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)
	start := func() (protocol.MirrorSnapshot, error) {
		return f.cli.StartMirror(ctx, protocol.MirrorStartRequest{WorkspaceID: f.wsID, TargetDir: f.checkout})
	}
	live := func(id string) {
		t.Helper()
		waitFor(t, 30*time.Second, "live mirror", func() bool {
			m := f.mirror(t, ctx, id)
			return m.State == protocol.MirrorLive && m.AppliedAt != nil
		})
	}
	gitT(t, f.source, "add", "-A")
	gitT(t, f.source, "commit", "--quiet", "-m", "cap retries")
	snap, err := start()
	if err != nil {
		t.Fatal(err)
	}
	live(snap.ID)

	// The source rewrites a commit it never pushed: the mirror follows, because that commit was its own.
	gitT(t, f.source, "commit", "--quiet", "--amend", "-m", "cap retries at three")
	head := gitT(t, f.source, "rev-parse", "HEAD")
	waitFor(t, 30*time.Second, "amended commit mirrored", func() bool { return f.mirror(t, ctx, snap.ID).HeadSHA == head })
	live(snap.ID)

	gitT(t, f.checkout, "config", "user.email", "test@kaji.dev")
	gitT(t, f.checkout, "config", "user.name", "Kaji Test")
	writeT(t, f.checkout, "mine.go", "package billing\n")
	gitT(t, f.checkout, "add", ".")
	gitT(t, f.checkout, "commit", "--quiet", "-m", "mine")
	mine := gitT(t, f.checkout, "rev-parse", "HEAD")
	if _, err := f.cli.PauseMirror(ctx, snap.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cli.PauseMirror(ctx, snap.ID, false); err == nil || !strings.Contains(err.Error(), "new commits") || strings.Contains(err.Error(), "discard") {
		t.Fatalf("resume over a commit: %v", err)
	}
	if err := f.cli.StopMirror(ctx, snap.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := start(); err == nil || !strings.Contains(err.Error(), "git branch <name> kaji-mirror/feature/retry-invoices") {
		t.Fatalf("a new mirror over a commit: %v", err)
	}
	if got := gitT(t, f.checkout, "rev-parse", "kaji-mirror/feature/retry-invoices"); got != mine {
		t.Fatalf("the branch moved to %s, away from the commit %s", got, mine)
	}

	// With the commit on another branch nothing is lost.
	gitT(t, f.checkout, "branch", "mine", "kaji-mirror/feature/retry-invoices")
	if snap, err = start(); err != nil {
		t.Fatal(err)
	}
	live(snap.ID)
	if got := gitT(t, f.checkout, "rev-parse", "HEAD"); got != head {
		t.Fatalf("mirror at %s, want %s", got, head)
	}
}

// The restore resets, cleans and switches the checkout, which must not stop in between when the client goes away.
func TestRestoringAMirrorGoesOnWithoutItsClient(t *testing.T) {
	repo := initRepo(t)
	d := &Daemon{git: git.NewService()}
	rec := store.MirrorRecord{Mirror: protocol.MirrorSnapshot{TargetDir: repo, OriginalBranch: "main"}}
	runGitCmd(t, repo, "switch", "-q", "-c", "kaji-mirror/feat")
	if err := os.WriteFile(filepath.Join(repo, "mirrored.txt"), []byte("applied\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var err error
	if rec.StatusHash, err = d.git.WorkingStateHash(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := d.restoreMirrorCheckout(gone, rec); err != nil {
		t.Fatal(err)
	}
	head, branch, clean, err := d.git.MirrorTargetState(t.Context(), repo)
	if err != nil || head == "" || branch != "main" || !clean {
		t.Fatalf("restored to %q on %q, clean %v, %v", head, branch, clean, err)
	}
}

// TestWorkspaceMirrorsHearOfTheSameChange lets one of two mirrors fetch a change before it is announced. The other one must still hear of it.
func TestWorkspaceMirrorsHearOfTheSameChange(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)
	d.watcher.SetOnTouch(func(string) {})
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Cart"})
	if err != nil {
		t.Fatal(err)
	}
	subscribe := func(id string) *wsClient {
		t.Helper()
		c := newIdleClient(id)
		c.applyAdmission(ownerAdmission(), protocol.Envelope{})
		if _, err := d.packWorkspaceMirror(ctx, c, protocol.WorkspaceMirrorPackageRequest{WorkspaceID: created.Workspace.ID, Subscribe: true}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := subscribe("first")
	writeFile(t, repo, "app.txt", "two\n")
	subscribe("second")
	d.emitWorkspaceMirrorChange(created.Workspace.ID)
	if len(first.sendCh) != 1 {
		t.Fatalf("the first mirror got %d events, want the change", len(first.sendCh))
	}
	d.emitWorkspaceMirrorChange(created.Workspace.ID)
	if len(first.sendCh) != 1 {
		t.Fatal("the same state was announced twice")
	}
}

// TestResumingAMirrorWaitsForItsApply resumes a mirror while a sync still writes the checkout. What the sync wrote is no local change.
func TestResumingAMirrorWaitsForItsApply(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, _, ctx := startCheckoutDaemon(t)
	before, err := d.git.WorkingStateHash(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	j := &mirrorJob{rec: store.MirrorRecord{StatusHash: before, Mirror: protocol.MirrorSnapshot{ID: "mir-1", SourceHostID: "gone", TargetDir: repo, Mode: protocol.MirrorModeLive, State: protocol.MirrorPaused, PauseReason: protocol.MirrorPauseUser}}}
	d.mirrors.mu.Lock()
	d.mirrors.jobs["mir-1"] = j
	d.mirrors.mu.Unlock()

	j.applyMu.Lock()
	resumed := make(chan error, 1)
	go func() {
		_, err := d.pauseMirror(ctx, protocol.MirrorPauseRequest{MirrorID: "mir-1"})
		resumed <- err
	}()
	time.Sleep(200 * time.Millisecond)
	writeFile(t, repo, "app.txt", "two\n")
	after, err := d.git.WorkingStateHash(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	d.updateMirror("mir-1", func(r *store.MirrorRecord) { r.StatusHash = after })
	j.applyMu.Unlock()
	if err := <-resumed; err != nil {
		t.Fatalf("resume: %v", err)
	}
}

// TestAMirrorGoesOnAfterTheDaemonStoppedDuringItsSync: a sync that the stop of the daemon cuts short says nothing about the checkout, so the next daemon follows the source again.
func TestAMirrorGoesOnAfterTheDaemonStoppedDuringItsSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)
	snap, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{WorkspaceID: f.wsID, TargetDir: f.checkout})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "first apply", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorLive && m.AppliedAt != nil
	})
	rt := &f.laptop.mirrors
	rt.mu.Lock()
	j := rt.jobs[snap.ID]
	rt.mu.Unlock()

	// As if the daemon stopped while the sync looks at the checkout.
	f.laptop.stopMirrors()
	f.laptop.syncMirror(j)
	if m := f.mirror(t, ctx, snap.ID); m.State != protocol.MirrorLive {
		t.Errorf("the mirror is %s (%s: %s)", m.State, m.PauseReason, m.Error)
	}

	f.laptop.Close()
	writeT(t, f.source, "retry.go", "package billing\n\nfunc Retry() { jitter() }\n")
	f.laptop = startTestDaemon(t, f.laptopHome)
	waitFor(t, 30*time.Second, "restarted mirror caught up", func() bool {
		return readT(t, f.checkout, "retry.go") == "package billing\n\nfunc Retry() { jitter() }\n"
	})
}

// TestAMirrorSaysThatItsSyncTookTooLong: a source that does not answer in time does not leave the mirror syncing for good.
func TestAMirrorSaysThatItsSyncTookTooLong(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newMirrorFixture(t, ctx)
	f.laptop.mirrors.limit = 3 * time.Second
	// The source gets no further than packing.
	f.build.mirrorSrc.mu.Lock()
	defer f.build.mirrorSrc.mu.Unlock()
	snap, err := f.cli.StartMirror(ctx, protocol.MirrorStartRequest{SourceHostID: f.host.ID, WorkspaceID: f.wsID, TargetDir: f.checkout})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the mirror to give up", func() bool {
		m := f.mirror(t, ctx, snap.ID)
		return m.State == protocol.MirrorPaused && m.PauseReason == protocol.MirrorPauseFailed && m.Error != ""
	})
}

// TestAMirrorHearsOfAChangeThatCouldNotBeRead has git fail while it reads a change. The mirror must hear of it without another change.
func TestAMirrorHearsOfAChangeThatCouldNotBeRead(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)
	d.watcher.SetOnTouch(func(string) {})
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Cart"})
	if err != nil {
		t.Fatal(err)
	}
	mirror := newIdleClient("mirror")
	mirror.applyAdmission(ownerAdmission(), protocol.Envelope{})
	if _, err := d.packWorkspaceMirror(ctx, mirror, protocol.WorkspaceMirrorPackageRequest{WorkspaceID: created.Workspace.ID, Subscribe: true}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "app.txt", "two\n")
	away := repo + "-away"
	if err := os.Rename(repo, away); err != nil {
		t.Fatal(err)
	}
	d.emitWorkspaceMirrorChange(created.Workspace.ID)
	if len(mirror.sendCh) != 0 {
		t.Fatal("a change was announced that could not be read")
	}
	if err := os.Rename(away, repo); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the change to be announced", func() bool { return len(mirror.sendCh) == 1 })
}
