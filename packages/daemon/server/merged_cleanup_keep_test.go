//go:build !js

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// forgeSays changes the answer about the pull request of branch.
func (b *mergeBench) forgeSays(branch string, fields map[string]any) {
	b.t.Helper()
	file := filepath.Join(b.pulls, strings.ReplaceAll(branch, "/", "_"))
	data, err := os.ReadFile(file)
	if err != nil {
		b.t.Fatal(err)
	}
	var pr map[string]any
	if err := json.Unmarshal(data, &pr); err != nil {
		b.t.Fatal(err)
	}
	for name, value := range fields {
		pr[name] = value
	}
	if data, err = json.Marshal(pr); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(file+".new", data, 0o600); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Rename(file+".new", file); err != nil {
		b.t.Fatal(err)
	}
}

// staysFor waits until the daemon says that the merge left the worktree of ws there, and why.
func (b *mergeBench) staysFor(ws protocol.Workspace, cause protocol.WorkspaceCleanupKeepCause) {
	b.t.Helper()
	var keep protocol.WorkspaceCleanupKeepCause
	waitFor(b.t, 20*time.Second, "what becomes of the worktree of "+ws.Branch, func() bool {
		for _, k := range b.d.gcStatus().MergedKept {
			if k.WorkspaceID == ws.ID {
				keep = k.Keep
				return true
			}
		}
		return !isDir(ws.Cwd)
	})
	if !isDir(ws.Cwd) || b.now(ws.ID).Archived {
		b.t.Errorf("%s: the worktree is gone", ws.Branch)
	} else if keep != cause {
		b.t.Errorf("%s stays because of %q, want %q", ws.Branch, keep, cause)
	}
}

// sweep is a round of garbage collection a day after anything happened in ws.
func (b *mergeBench) sweep(ws protocol.Workspace) {
	b.t.Helper()
	backdateWorkspace(b.t, b.d, ws.ID, 1)
	if _, err := b.cl.CollectGarbage(b.t.Context(), false); err != nil {
		b.t.Fatal(err)
	}
}

// The sessions of a merged pull request may look idle although something goes on in the worktree, or is to.
func TestMergeLeavesWhatGoesOnThere(t *testing.T) {
	b := newMergeBench(t)
	session := func(ws protocol.Workspace, prompt string) protocol.SessionSnapshot {
		t.Helper()
		res, err := b.cl.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		if prompt != "" {
			if _, err := b.cl.WaitForFinish(t.Context(), res.ID, 10000); err != nil {
				t.Fatal(err)
			}
		}
		return res
	}
	for _, c := range []struct {
		branch  string
		cause   protocol.WorkspaceCleanupKeepCause
		prepare func(ws protocol.Workspace) error
	}{
		{"feat/background", protocol.KeepProcessRunning, func(ws protocol.Workspace) error {
			session(ws, "Keep the watcher running in the background")
			return nil
		}},
		{"feat/waits", protocol.KeepSessionRunning, func(ws protocol.Workspace) error {
			holder, waiter := session(protocol.Workspace{Cwd: b.repo}, ""), session(ws, "")
			for _, id := range []string{holder.ID, waiter.ID} {
				if _, err := b.cl.AcquireSessionLock(t.Context(), protocol.SessionLockRequest{SessionID: id, Cwd: b.repo, Resource: "release"}); err != nil {
					return err
				}
			}
			if _, err := b.cl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: waiter.ID, Text: "go on once you have the lock"}); err != nil {
				return err
			}
			waitFor(t, 20*time.Second, "the session to wait for the lock", func() bool {
				a, _ := b.d.sessions.Get(waiter.ID)
				return a.WaitingOn != nil && a.Status == protocol.SessionStatusIdle
			})
			return nil
		}},
		{"feat/later", "planned", func(ws protocol.Workspace) error {
			_, err := b.cl.SendLater(t.Context(), protocol.LaterAddRequest{SessionID: session(ws, "").ID, Text: "and now the docs", SendAt: time.Now().Add(time.Hour)})
			return err
		}},
		{"feat/schedule", "planned", func(ws protocol.Workspace) error {
			_, err := b.cl.CreateSchedule(t.Context(), protocol.Schedule{Name: "nightly", Cron: "0 3 1 1 *", Cwd: ws.Cwd, Provider: "demo", Prompt: "check"})
			return err
		}},
		{"feat/heartbeat", "planned", func(ws protocol.Workspace) error {
			_, err := b.cl.CreateSchedule(t.Context(), protocol.Schedule{Name: "look again", Cron: "0 3 1 1 *", TargetSessionID: session(ws, "").ID, Prompt: "check"})
			return err
		}},
		{"feat/kept", "planned", func(ws protocol.Workspace) error {
			_, err := b.d.store.SaveSchedule(protocol.Schedule{ID: "digest", Name: "digest", Cron: "0 3 1 1 *", Cwd: b.repo, Isolation: protocol.ScheduleIsolationWorktree, Provider: "demo", Prompt: "check", KeepSession: true, KeptSessionID: session(ws, "").ID})
			return err
		}},
		{"feat/workflow", "planned", func(ws protocol.Workspace) error {
			return b.d.store.SaveWorkflowRun(protocol.WorkflowRun{ID: "run", WorkflowID: "release", Status: "waiting_gate", Cwd: ws.Cwd, StartedAt: time.Now()})
		}},
		{"feat/snoozed", "planned", func(ws protocol.Workspace) error {
			_, err := b.cl.SetWorkspaceSnooze(t.Context(), protocol.WorkspaceSnoozeRequest{WorkspaceID: ws.ID, Indefinite: true})
			return err
		}},
	} {
		ws, merge := b.open(c.branch)
		if err := c.prepare(ws); err != nil {
			t.Fatalf("%s: %v", c.branch, err)
		}
		merge()
		b.staysFor(ws, c.cause)
	}
}

func TestSessionsThatGoOnByThemselves(t *testing.T) {
	soon := time.Now().Add(time.Hour)
	for name, c := range map[string]struct {
		session protocol.SessionSnapshot
		want    bool
	}{
		"idle":               {protocol.SessionSnapshot{}, false},
		"queued message":     {protocol.SessionSnapshot{QueuedMessages: []protocol.QueuedMessage{{}}}, true},
		"background agent":   {protocol.SessionSnapshot{ProviderSubagents: []protocol.ProviderSubagent{{Status: protocol.ProviderSubagentRunning}}}, true},
		"active goal":        {protocol.SessionSnapshot{Goal: &protocol.SessionGoal{Status: protocol.GoalActive}}, true},
		"paused goal":        {protocol.SessionSnapshot{Goal: &protocol.SessionGoal{Status: protocol.GoalPaused}}, false},
		"usage limit":        {protocol.SessionSnapshot{UsageLimit: &protocol.SessionUsageLimit{AutoResume: true, ResetAt: &soon}}, true},
		"archived with goal": {protocol.SessionSnapshot{Archived: true, Goal: &protocol.SessionGoal{Status: protocol.GoalActive}}, false},
	} {
		c.session.Status = protocol.SessionStatusIdle
		var rt cleanupWSRuntime
		if rt.addSession(&c.session); rt.goesOn != c.want || rt.agentRunning {
			t.Errorf("%s: %+v, want goesOn %v", name, rt, c.want)
		}
	}
}

// Two pull requests can have the same branch, such as one into main and one into a release. The merge of the first is not the end of the work.
func TestMergeLeavesABranchWithAnotherOpenPullRequest(t *testing.T) {
	b := newMergeBench(t)
	ws, _ := b.open("feat/twice")
	head := strings.TrimSpace(gitCmd(t, ws.Cwd, "rev-parse", "HEAD"))
	b.d.cleanUpMerged(ws.Cwd, protocol.PullRequestInfo{Number: 99, State: "merged", URL: "https://github.com/acme/app/pull/99", HeadBranch: ws.Branch, BaseBranch: "release", HeadSHA: head})
	if !isDir(ws.Cwd) || b.now(ws.ID).Archived {
		t.Fatal("the worktree of an open pull request is gone")
	}
	// The forge does not answer now.
	if err := os.WriteFile(filepath.Join(b.pulls, "feat_twice"), []byte("no answer"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.d.cleanUpMerged(ws.Cwd, protocol.PullRequestInfo{Number: 99, State: "merged", URL: "https://github.com/acme/app/pull/99", HeadBranch: ws.Branch, BaseBranch: "release", HeadSHA: head})
	if !isDir(ws.Cwd) || b.now(ws.ID).Archived {
		t.Error("the worktree is gone while nobody knows about the open pull request")
	}
}

// A forge that does not say which commits it merged leaves it to the base branch to tell whether everything is in it.
func TestMergeOfUnknownCommits(t *testing.T) {
	b := newMergeBench(t)
	merged, merge := b.open("feat/all")
	merge()
	b.forgeSays(merged.Branch, map[string]any{"headRefOid": ""})
	ahead, merge := b.open("feat/more")
	b.commit(ahead.Cwd, "follow-up.txt")
	gitCmd(t, ahead.Cwd, "push", "--quiet", "origin", "HEAD:refs/heads/kept")
	b.forgeSays(ahead.Branch, map[string]any{"headRefOid": ""})
	waitFor(t, 20*time.Second, "the pull request without its commit", func() bool { return cleanupStoredPR(b.now(ahead.ID)).HeadSHA == "" })
	merge()
	b.forgeSays(ahead.Branch, map[string]any{"headRefOid": ""})
	waitFor(t, 20*time.Second, "the merge", func() bool {
		pr := cleanupStoredPR(b.now(ahead.ID))
		return pr.State == "merged" && pr.HeadSHA == ""
	})
	b.sweep(ahead)
	b.staysFor(ahead, protocol.KeepUnmerged)
	waitFor(t, 20*time.Second, "the merged one to go", func() bool { return !isDir(merged.Cwd) })
}

// A workspace made for a branch that was merged long ago is there to be used.
func TestWorkspaceMadeAfterTheMergeStays(t *testing.T) {
	b := newMergeBench(t)
	ws, merge := b.open("feat/old")
	if err := os.Rename(filepath.Join(b.pulls, "feat_old"), filepath.Join(b.pulls, "away")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the pull request to be gone", func() bool { return cleanupStoredPR(b.now(ws.ID)) == nil })
	merge()
	b.forgeSays(ws.Branch, map[string]any{"mergedAt": time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)})
	waitFor(t, 20*time.Second, "the merge", func() bool {
		pr := cleanupStoredPR(b.now(ws.ID))
		return pr != nil && pr.State == "merged"
	})
	b.sweep(ws)
	if !isDir(ws.Cwd) {
		t.Error("the worktree is gone")
	}
	b.forgeSays(ws.Branch, map[string]any{"mergedAt": time.Now().UTC().Format(time.RFC3339), "title": "merged just now"})
	waitFor(t, 20*time.Second, "the other time", func() bool { return cleanupStoredPR(b.now(ws.ID)).Title == "merged just now" })
	b.sweep(ws)
	b.gone(ws)
}

// The user archived a workspace, its pull request was merged, and the user takes the workspace back. That one stays, while a merge that comes after it still cleans up.
func TestWorkspaceTakenBackStaysAfterTheMerge(t *testing.T) {
	b := newMergeBench(t)
	archived, mergeArchived := b.open("feat/archived")
	open, mergeOpen := b.open("feat/open")
	for _, ws := range []protocol.Workspace{archived, open} {
		if _, err := b.cl.ArchiveWorkspace(t.Context(), ws.ID, false, false); err != nil {
			t.Fatal(err)
		}
	}
	mergeArchived()
	for _, ws := range []protocol.Workspace{archived, open} {
		if _, err := b.cl.UndoArchiveWorkspace(t.Context(), ws.ID); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, 20*time.Second, "the merge to be seen", func() bool { return cleanupStoredPR(b.now(archived.ID)).State == "merged" })
	b.sweep(archived)
	if !isDir(archived.Cwd) || b.now(archived.ID).Archived {
		t.Error("the workspace that was taken back is gone")
	}
	waitFor(t, 20*time.Second, "the open pull request to be seen", func() bool { return b.now(open.ID).AutoArchivedPRURL == "" })
	mergeOpen()
	if ev := b.event("the removal", open); ev.Outcome != protocol.CleanupRemoved {
		t.Errorf("event = %+v", ev)
	}
	b.gone(open)
}
