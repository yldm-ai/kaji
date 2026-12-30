//go:build !js

package server

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// mergedRetry is how often the worktrees that a merge left are looked at again, as a session was at work there or something was not committed.
	mergedRetry = 10 * time.Minute
	// mergedWait is how long a merge waits for a cleanup that is running. After it the sweep of garbage collection finds the worktree.
	mergedWait = 10 * time.Minute
)

// mergedKept is the worktree of a merged pull request that is still there. Reported is the cause that was sent as an event, so that each is sent once.
type mergedKept struct {
	protocol.GCKept
	Reported string `json:"reported,omitempty"`
}

// pullRequestMerged cleans up after the merge of pr. workspaceID is the workspace of the session it belongs to, empty when that is not known here.
func (d *Daemon) pullRequestMerged(pr protocol.HookPullRequest, workspaceID string) {
	go func() {
		targets, err := d.cleanupTargets("")
		if err != nil {
			return
		}
		seen := protocol.PullRequestInfo{Number: pr.Number, Title: pr.Title, State: "merged", URL: pr.URL, HeadBranch: pr.Branch, BaseBranch: pr.BaseBranch, HeadSHA: pr.HeadSHA, ProjectPath: pr.ProjectPath}
		var done []string
		for _, ws := range targets {
			stored := cleanupStoredPR(ws)
			mine := ws.ID == workspaceID || stored != nil && stored.URL == pr.URL
			if !mine && pr.Branch != "" && pr.HeadRepository == "" && ws.Branch == pr.Branch {
				if proj, ok, err := d.store.GetProject(ws.ProjectID); err == nil && ok {
					mine = strings.EqualFold(gitHubRepository(cmp.Or(proj.RemoteURL, d.pulls.remote(proj.Path))), pr.ProjectPath)
				}
			}
			if root := absRoot(ws.Cwd); mine && !slices.Contains(done, root) {
				done = append(done, root)
				d.cleanUpMerged(ws.Cwd, seen)
			}
		}
	}()
}

// autoArchiveIfSafe is cleanUpMerged for a reader that only knows the URL.
func (d *Daemon) autoArchiveIfSafe(cwd string, prURL string) {
	d.cleanUpMerged(cwd, protocol.PullRequestInfo{URL: prURL})
}

// cleanUpMerged archives the workspaces of the checkout at cwd and removes its worktree and its branch, now that the pull request seen is merged. The rules of workspace cleanup decide: what they protect stays, is reported, and is looked at again later.
func (d *Daemon) cleanUpMerged(cwd string, seen protocol.PullRequestInfo) {
	ctx, cancel := context.WithTimeout(context.Background(), mergedWait)
	defer cancel()
	defer context.AfterFunc(d.gc.stopped, cancel)()
	fresh := d.git.Status(ctx, cwd, "")
	pr := fresh.PullRequest
	if pr == nil || !strings.EqualFold(pr.State, "merged") || pr.URL != seen.URL {
		if d.goesOnInAnother(cwd, pr, seen) {
			return
		}
		// The forge may not answer now, or another pull request has the branch. The same commit is proof enough.
		if seen.HeadSHA == "" || seen.HeadSHA != fresh.HeadSHA {
			return
		}
		pr = &seen
	}
	// Once its sessions are archived, nothing polls the pull request any more.
	d.cr.noteMerged(pr.URL)
	targets, err := d.cleanupTargets("")
	if err != nil {
		return
	}
	root := filepath.Clean(absRoot(cwd))
	reader := d.newMergedReader()
	var ids []string
	for _, ws := range targets {
		if absRoot(ws.Cwd) != root || !d.workspaceMergedRuleOn(ws) {
			continue
		}
		// Without an answer from the forge the last one counts.
		if d.goesOnInAnother(cwd, cleanupStoredPR(ws), *pr) {
			return
		}
		saved, ok, err := d.store.UpdateWorkspace(ws.ID, func(cur *protocol.Workspace) bool {
			st := fresh
			st.PullRequest = pr
			cur.CheckoutStatus = &st
			return true
		})
		if err != nil || !ok {
			continue
		}
		reader.fetchBase(ctx, saved)
		ids = append(ids, ws.ID)
	}
	if len(ids) == 0 {
		return
	}
	for {
		_, err := d.cleanUpWorkspaces(ctx, protocol.CleanupTriggerMerged, ids, cleanupMode{gc: true, merged: true})
		if !errors.Is(err, errCleanupRunning) {
			if err != nil {
				d.logger().Warn("clean up after a merge", "pr", pr.URL, "err", err)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// goesOnInAnother reports whether known is another pull request of the branch than the merged one and still open, such as one into a second branch. Its merge is the end of the work.
func (d *Daemon) goesOnInAnother(cwd string, known *protocol.PullRequestInfo, merged protocol.PullRequestInfo) bool {
	if known == nil || known.URL == merged.URL || !strings.EqualFold(known.State, "open") && !strings.EqualFold(known.State, "draft") {
		return false
	}
	d.logger().Info("worktree of a merged pull request", "path", cwd, "pr", merged.URL, "outcome", protocol.CleanupKept, "why", "another pull request of its branch is open", "open", known.URL)
	return true
}

// retryMergedWorktrees looks again at the worktrees that stayed after a merge. Those where something happened within the last hour stay on.
func (d *Daemon) retryMergedWorktrees(ctx context.Context) {
	g := d.gc
	g.mu.Lock()
	ids := slices.Sorted(maps.Keys(g.record.Merged))
	g.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	if _, err := d.cleanUpWorkspaces(ctx, protocol.CleanupTriggerMerged, ids, cleanupMode{gc: true}); err != nil && !errors.Is(err, errCleanupRunning) {
		d.logger().Warn("clean up after merges", "err", err)
	}
}

// noteMergedWorktrees records and reports what run did with the worktrees of merged pull requests. ids are the workspaces it was limited to, none for all; whole says that it got through them.
func (d *Daemon) noteMergedWorktrees(run protocol.WorkspaceCleanupRun, ids []string, whole bool) {
	g := d.gc
	if g == nil {
		return
	}
	var events []protocol.HookCleanup
	g.mu.Lock()
	before := g.record.Merged
	after := maps.Clone(before)
	if after == nil {
		after = map[string]mergedKept{}
	}
	// What a run looked at and has no row for is no longer under the rule, or gone.
	if whole && len(ids) == 0 && run.Trigger == protocol.CleanupTriggerGC {
		clear(after)
	}
	if whole {
		for _, id := range ids {
			delete(after, id)
		}
	}
	for _, row := range run.Rows {
		delete(after, row.WorkspaceID)
		if row.Reason != protocol.CleanupReasonMerged {
			continue
		}
		ev := protocol.HookCleanup{WorkspaceID: row.WorkspaceID, Title: row.Title, Path: row.Path, Branch: row.Branch, PullRequest: row.PullRequest, Outcome: row.Outcome, Keep: row.Keep, BranchKept: row.BranchKept}
		if row.Outcome == protocol.CleanupRemoved {
			ev.FreedBytes = row.SizeBytes
			events = append(events, ev)
			continue
		}
		k := mergedKept{GCKept: protocol.GCKept{Path: row.Path, WorkspaceID: row.WorkspaceID, Title: row.Title, Keep: row.Keep, PullRequest: row.PullRequest, Error: row.Error}}
		if old := before[row.WorkspaceID]; old.PullRequest == row.PullRequest {
			k.Reported = old.Reported
		}
		if cause := cmp.Or(row.Error, string(row.Keep)); !row.Keep.Passing() && k.Reported != cause {
			k.Reported, ev.Why = cause, k.Why()
			events = append(events, ev)
		} else if old := before[row.WorkspaceID]; row.Keep.Passing() && old.Keep != row.Keep {
			// It is not worth an event, but whoever wonders why the worktree is there finds it in the log.
			d.logger().Info("worktree of a merged pull request", "workspace", row.WorkspaceID, "path", row.Path, "pr", row.PullRequest, "outcome", row.Outcome, "why", k.Why())
		}
		after[row.WorkspaceID] = k
	}
	var err error
	if !maps.Equal(before, after) {
		g.record.Merged = after
		err = g.saveLocked()
	}
	g.mu.Unlock()
	if err != nil {
		d.logger().Warn("remember the worktrees of merged pull requests", "err", err)
	}
	for _, ev := range events {
		d.logger().Info("worktree of a merged pull request", "workspace", ev.WorkspaceID, "path", ev.Path, "pr", ev.PullRequest, "outcome", ev.Outcome, "why", ev.Why, "branchKept", ev.BranchKept)
		d.eventHooks.publish(protocol.HookEvent{Type: protocol.HookWorktreeCleanup, Cleanup: &ev})
	}
}

// mergedReader brings what is known of pull requests up to date during one run.
type mergedReader struct {
	d *Daemon
	// fetched are the base branches that were fetched, or could not be.
	fetched map[string]bool
	// blind is set once the forge did not answer, so that the run does not wait for it again and again.
	blind bool
}

func (d *Daemon) newMergedReader() *mergedReader {
	return &mergedReader{d: d, fetched: map[string]bool{}}
}

// read returns ws with the state of its pull request. The poller only follows workspaces that are not archived, so one that was archived before the merge is read here.
func (r *mergedReader) read(ctx context.Context, ws protocol.Workspace, save bool) protocol.Workspace {
	if !isDir(ws.Cwd) || !r.d.workspaceMergedRuleOn(ws) {
		return ws
	}
	pr := cleanupStoredPR(ws)
	merged := pr != nil && strings.EqualFold(pr.State, "merged")
	if (ws.Archived && !merged || merged && pr.HeadSHA == "") && !r.blind {
		found, err := r.d.git.PullRequestForCheckout(ctx, ws.Cwd)
		r.blind = err != nil
		if found != nil && strings.EqualFold(found.State, "merged") {
			set := func(cur *protocol.Workspace) bool {
				st := protocol.CheckoutStatus{Cwd: ws.Cwd, IsGitRepo: true, Branch: ws.Branch, BaseBranch: ws.BaseBranch}
				if cur.CheckoutStatus != nil {
					st = *cur.CheckoutStatus
				}
				st.PullRequest = found
				cur.CheckoutStatus = &st
				return true
			}
			set(&ws)
			merged = true
			if save {
				if _, _, err := r.d.store.UpdateWorkspace(ws.ID, set); err != nil {
					r.d.logger().Warn("remember a merged pull request", "workspace", ws.ID, "err", err)
				}
			}
		}
	}
	if merged {
		r.fetchBase(ctx, ws)
	}
	return ws
}

// fetchBase fetches the branch that the pull request of ws was merged into, so that git can tell what is in it.
func (r *mergedReader) fetchBase(ctx context.Context, ws protocol.Workspace) {
	base := ws.BaseBranch
	if pr := cleanupStoredPR(ws); pr != nil {
		base = cmp.Or(pr.BaseBranch, base)
	}
	dir := r.d.worktreeSourceCheckout(ws)
	key := dir + "\x00" + base
	if base == "" || dir == "" || r.fetched[key] {
		return
	}
	r.fetched[key] = true
	if err := r.d.git.FetchBranch(ctx, dir, base); err != nil {
		r.d.logger().Info("the base branch of a merged pull request was not fetched", "workspace", ws.ID, "branch", base, "err", err)
	}
}

// maybeAutoArchiveMergedPR implements Paseo's auto-archive-on-merge latch, the real-time half of the workspace cleanup merged rule: remember the URL of an open PR per checkout, and when that same PR is later seen merged, hand off to autoArchiveIfSafe, which re-reads the checkout and archives only when it is safe.
func (d *Daemon) maybeAutoArchiveMergedPR(cwd string, status protocol.CheckoutStatus) {
	on := d.mergedCleanupRuleOn()
	d.prLatchMu.Lock()
	if d.openPRLatch == nil {
		d.openPRLatch = make(map[string]string)
	}
	if !on {
		delete(d.openPRLatch, cwd)
		d.prLatchMu.Unlock()
		return
	}
	pr := status.PullRequest
	state := ""
	if pr != nil {
		state = strings.ToLower(strings.TrimSpace(pr.State))
	}
	if state != "merged" {
		if state == "open" && pr.URL != "" {
			d.openPRLatch[cwd] = pr.URL
		} else {
			delete(d.openPRLatch, cwd)
		}
		d.prLatchMu.Unlock()
		return
	}
	latched := d.openPRLatch[cwd]
	delete(d.openPRLatch, cwd)
	d.prLatchMu.Unlock()
	if latched == "" || latched != pr.URL {
		return
	}
	go d.autoArchiveIfSafe(cwd, pr.URL)
}
