//go:build !js

package server

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func linkPR(t *testing.T, d *Daemon, sessionID, url, state, sha string) {
	t.Helper()
	ref, ok := protocol.ParseChangeRequestURL(url)
	if !ok {
		t.Fatal(url)
	}
	if err := d.store.SaveSessionPRRef(protocol.SessionPRRef{SessionID: sessionID, Origin: protocol.SessionPRRefCreated, FirstSeenAt: time.Now(), ChangeRequestRef: ref, Status: &protocol.ChangeRequestStatus{State: state, HeadSha: sha}}); err != nil {
		t.Fatal(err)
	}
}

// A session is closed once its own pull requests are merged, without archive_finished_after, and only when nothing says that it is not over.
func TestSessionsWithMergedWorkAreArchived(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ArchiveFinishedAfter = "off" }); err != nil {
		t.Fatal(err)
	}
	const pull = "https://github.com/acme/app/pull/"
	report := func(id string, r protocol.SessionProgressReport) {
		t.Helper()
		r.SessionID = id
		if _, err := d.sessions.ReportProgress(r); err != nil {
			t.Fatal(err)
		}
	}
	merged, said, none, open, midway, asks := finishedIn(t, d, t.TempDir()), finishedIn(t, d, t.TempDir()), finishedIn(t, d, t.TempDir()), finishedIn(t, d, t.TempDir()), finishedIn(t, d, t.TempDir()), finishedIn(t, d, t.TempDir())
	linkPR(t, d, merged.ID, pull+"6", "closed", "")
	linkPR(t, d, merged.ID, pull+"7", "merged", "")
	linkPR(t, d, said.ID, pull+"8", "merged", "")
	report(said.ID, protocol.SessionProgressReport{Phase: protocol.PhaseDone, PullRequest: pull + "8"})
	linkPR(t, d, open.ID, pull+"9", "merged", "")
	linkPR(t, d, open.ID, pull+"10", "open", "")
	linkPR(t, d, midway.ID, pull+"11", "merged", "")
	report(midway.ID, protocol.SessionProgressReport{Phase: protocol.PhaseTesting})
	linkPR(t, d, asks.ID, pull+"12", "merged", "")
	report(asks.ID, protocol.SessionProgressReport{Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: protocol.NeedApproval, Text: "May I deploy?"}}})

	// A squash merge leaves the commits of the branch on no remote. Changes from after it are not in the pull request.
	squashed, dirty := remoteRepo(t), remoteRepo(t)
	for i, repo := range []string{squashed, dirty} {
		gitCmd(t, repo, "checkout", "-b", "feat/x")
		writeFile(t, repo, "app.txt", "two\n")
		gitCmd(t, repo, "commit", "-am", "change "+string(rune('a'+i)))
	}
	head := func(repo string) string { return d.git.Status(t.Context(), repo, "").HeadSHA }
	inSquashed, inDirty := finishedIn(t, d, squashed), finishedIn(t, d, dirty)
	linkPR(t, d, inSquashed.ID, pull+"13", "merged", head(squashed))
	linkPR(t, d, inDirty.ID, pull+"14", "merged", head(dirty))
	writeFile(t, dirty, "app.txt", "three\n")

	archivePass(t, d, 50*time.Minute)
	if n := len(d.sessions.List("", false)); n != 8 {
		t.Fatalf("%d sessions left within the first hour, want 8", n)
	}
	archivePass(t, d, 2*time.Hour)
	for name, c := range map[string]struct {
		id string
		pr int
	}{"merged": {merged.ID, 7}, "merged and said to be done": {said.ID, 8}, "squashed": {inSquashed.ID, 13}} {
		if got, _ := d.sessions.Get(c.id); !got.Archived || got.Finish == nil || got.Finish.MergedPR != c.pr {
			t.Errorf("%s: archived = %v, %+v", name, got.Archived, got.Finish)
		}
	}
	for name, id := range map[string]string{"without a pull request": none.ID, "with another one open": open.ID, "stopped while testing": midway.ID, "asks for something": asks.ID, "with changes": inDirty.ID} {
		if got, _ := d.sessions.Get(id); got.Archived {
			t.Errorf("the session %s was archived", name)
		}
	}
	if got, _ := d.sessions.Get(inDirty.ID); got.Finish.Kept == nil || got.Finish.Kept.Cause != protocol.KeepUncommitted {
		t.Errorf("nothing says why it stays: %+v", got.Finish)
	}

	// Someone who takes one back keeps it, until it has worked again.
	if _, err := d.sessions.Archive(merged.ID, false); err != nil {
		t.Fatal(err)
	}
	archivePass(t, d, 1000*time.Hour)
	if got, _ := d.sessions.Get(merged.ID); got.Archived {
		t.Error("a session that was taken back was archived again")
	}
}

func TestMergedRuleOffKeepsSessions(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.AutoArchiveMerge, c.ArchiveFinishedAfter = false, "off" }); err != nil {
		t.Fatal(err)
	}
	a := finishedIn(t, d, t.TempDir())
	linkPR(t, d, a.ID, "https://github.com/acme/app/pull/7", "merged", "")
	archivePass(t, d, 1000*time.Hour)
	if got, _ := d.sessions.Get(a.ID); got.Archived {
		t.Error("archived although the rule is off")
	}
}

// The worktree goes with the last session in it.
func TestClosingTheLastSessionRemovesTheWorktree(t *testing.T) {
	b := newMergeBench(t)
	ws, merge := b.open("feat/close")
	a := finishedIn(t, b.d, ws.Cwd, func(r *protocol.CreateSessionRequest) { r.WorkspaceID = ws.ID })
	head := b.d.git.Status(t.Context(), ws.Cwd, "").HeadSHA
	url := merge()
	waitFor(t, 20*time.Second, "the merge to be seen", func() bool {
		pr := cleanupStoredPR(b.now(ws.ID))
		return pr != nil && pr.State == "merged"
	})
	if !isDir(ws.Cwd) {
		t.Fatal("the worktree went while the rule was off")
	}
	linkPR(t, b.d, a.ID, url, "merged", head)
	if _, err := b.d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.AutoArchiveMerge = true }); err != nil {
		t.Fatal(err)
	}
	archivePass(t, b.d, 2*time.Hour)
	waitFor(t, 30*time.Second, "the worktree to go", func() bool { return !isDir(filepath.Clean(ws.Cwd)) })
	if got, _ := b.d.sessions.Get(a.ID); !got.Archived {
		t.Errorf("the session stays: %+v", got.Finish)
	}

	// Taking the workspace back brings the session along, so that nothing takes it for finished at once.
	waitFor(t, 20*time.Second, "the cleanup to end", func() bool {
		_, err := b.d.restoreWorkspaceRecovery(t.Context(), ws.ID)
		return err == nil
	})
	archivePass(t, b.d, 23*time.Hour)
	if got, _ := b.d.sessions.Get(a.ID); got.Archived || !isDir(ws.Cwd) {
		t.Errorf("after taking it back: archived = %v, folder = %v", got.Archived, isDir(ws.Cwd))
	}
}

func TestOldWaitsAreRechecked(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	wait := func(labels map[string]string) string {
		t.Helper()
		a := finishedIn(t, d, t.TempDir(), func(r *protocol.CreateSessionRequest) { r.Config.Labels = labels })
		if _, err := d.sessions.ReportProgress(protocol.SessionProgressReport{SessionID: a.ID, Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: protocol.NeedDecision, Text: "Which colour?"}}}); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	bot := wait(map[string]string{"kaji.bot_id": "bot-1"})
	var ids []string
	for range recheckMost + 1 {
		ids = append(ids, wait(nil))
	}
	times := func(id string) int {
		a, _ := d.sessions.Get(id)
		if a.Progress == nil || a.Progress.Recheck == nil {
			return 0
		}
		return a.Progress.Recheck.Times
	}
	sum := func() (n int) {
		for _, id := range ids {
			n += times(id)
		}
		return n
	}
	pass := func(after time.Duration) {
		t.Helper()
		if err := d.recheckWaits(t.Context(), time.Now().Add(after)); err != nil {
			t.Fatal(err)
		}
	}
	pass(time.Hour)
	if sum() != 0 {
		t.Fatal("rechecked too early")
	}
	pass(3 * time.Hour)
	if sum() != recheckMost || times(bot) != 0 {
		t.Fatalf("%d rechecks in one pass, %d of the bot", sum(), times(bot))
	}
	pass(3 * time.Hour)
	if sum() != recheckMost+1 {
		t.Fatalf("%d rechecks after the second pass", sum())
	}
}
