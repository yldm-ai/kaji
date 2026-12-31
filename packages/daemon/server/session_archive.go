//go:build !js

package server

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/workflows"
	"github.com/yldm-ai/kaji/packages/daemon/system/resources"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// sessionArchiveInterval spaces the passes; sessionArchiveStartupDelay keeps the first one off the daemon's busy start.
	sessionArchiveInterval     = 15 * time.Minute
	sessionArchiveStartupDelay = 10 * time.Minute
)

// startSessionArchive archives finished sessions from time to time until the returned function is called, which waits for a pass that is running.
func (d *Daemon) startSessionArchive() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := d.reconcileStaleWaits(ctx, time.Now()); err != nil && ctx.Err() == nil {
			d.logger().Warn("reconcile stale waits on startup", "error", err)
		}
		if err := d.archiveFinishedSessions(ctx, time.Now()); err != nil && ctx.Err() == nil {
			d.logger().Warn("archive finished sessions on startup", "error", err)
		}
		t := time.NewTimer(sessionArchiveStartupDelay)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if err := d.archiveFinishedSessions(ctx, time.Now()); err != nil && ctx.Err() == nil {
				d.logger().Warn("archive finished sessions", "error", err)
			}
			if err := d.recheckWaits(ctx, time.Now()); err != nil && ctx.Err() == nil {
				d.logger().Warn("check old waits again", "error", err)
			}
			t.Reset(sessionArchiveInterval)
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// archiveFinishedSessions archives the sessions that are done or closed for longer than archive_finished_after, failed sessions after archive_failed_after, and those whose pull requests are merged an hour after they are done while the merged rule of cleanup is on. On done sessions whose time has passed it notes which work keeps them; failed sessions only wait for open pull requests or pending sign-in rechecks, while worktree cleanup snapshots any uncommitted work before removing the folder. The worktree goes with the last session in it.
func (d *Daemon) archiveFinishedSessions(ctx context.Context, now time.Time) error {
	cfg := d.cfgMgr.Config()
	delay, err := cfg.ArchiveFinishedDelay()
	if err != nil {
		return err
	}
	failedDelay, err := cfg.ArchiveFailedDelay()
	if err != nil {
		return err
	}
	recheckDelay, err := cfg.RecheckNeedsDelay()
	if err != nil {
		return err
	}
	sessions := d.sessions.List("", false)
	list, err := d.store.ListWorkspaces(true)
	if err != nil {
		return err
	}
	workspaces := make(map[string]protocol.Workspace, len(list))
	for _, ws := range list {
		workspaces[ws.ID] = ws
	}
	inUse := map[time.Duration]map[string]bool{}
	used := func(after time.Duration) (map[string]bool, error) {
		if out, ok := inUse[after]; ok {
			return out, nil
		}
		out, err := d.sessionsInUse(sessions, now.Add(-after))
		inUse[after] = out
		return out, err
	}
	watched := map[string][]string{}
	for _, w := range d.cr.watches.List("") {
		watched[w.SessionID] = append(watched[w.SessionID], w.URL)
	}
	seen := map[string]*protocol.SessionKept{}
	left := map[string]string{}
	for _, a := range sessions {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if a.Finish == nil {
			continue
		}
		ws, known := workspaces[a.WorkspaceID]
		age := now.Sub(a.Finish.At)
		var merged []protocol.SessionPRRef
		if age >= cleanupGrace && !a.Finish.Restored && d.workspaceMergedRuleOn(ws) {
			merged = d.workMerged(a)
		}
		isFailed := protocol.SessionHookState(a) == protocol.HookStateFailed
		after := delay
		if isFailed {
			after = failedDelay
		}
		if len(merged) > 0 && (after == 0 || cleanupGrace < after) {
			after = cleanupGrace
		}
		if after == 0 {
			if a.Finish.Kept != nil {
				if err := d.sessions.KeepFinished(a.ID, a.Finish.At, nil); err != nil {
					return err
				}
			}
			continue
		}
		if age < after {
			continue
		}
		needed, err := used(after)
		if err != nil {
			return err
		}
		var kept *protocol.SessionKept
		skip := needed[a.ID] || !archivableSession(a) || (known && !ws.Archived && (ws.Pinned || ws.SnoozedUntil != nil)) || (isFailed && (!known || !ws.Archived) && d.sessions.ReadyForChecks(a.ID) && session.SignInRecheckPending(a, recheckDelay))
		if !skip {
			var prRefs []protocol.SessionPRRef
			if isFailed {
				prRefs, _ = d.store.ListSessionPRRefs(a.ID)
			}
			for _, url := range watched[a.ID] {
				if slices.ContainsFunc(merged, func(r protocol.SessionPRRef) bool { return r.URL == url }) {
					continue
				}
				if isFailed && prRefClosedOrMerged(prRefs, url) {
					continue
				}
				number, _ := strconv.Atoi(path.Base(url))
				kept = &protocol.SessionKept{Cause: protocol.KeepOpenPR, PullRequest: number}
			}
			if kept == nil {
				if isFailed {
					kept = d.failedSessionOpenPR(a, ws, merged, prRefs)
				} else {
					kept = d.sessionKept(ctx, a, ws, merged, seen)
				}
			}
			if ctx.Err() != nil {
				// Git was interrupted, which says nothing about the work.
				return ctx.Err()
			}
		}
		if skip || kept != nil {
			err = d.sessions.KeepFinished(a.ID, a.Finish.At, kept)
		} else {
			number := 0
			if len(merged) > 0 {
				number, _ = strconv.Atoi(path.Base(merged[len(merged)-1].URL))
			}
			var archived bool
			archived, err = d.sessions.ArchiveFinished(a.ID, a.Finish.At, number)
			if archived {
				d.logger().Info("archived a finished session", "session", a.ID, "pr", number, "failed", isFailed)
			}
			if archived && number > 0 && known {
				left[ws.ID] = ws.Cwd
			}
		}
		if err != nil {
			d.logger().Warn("archive finished session", "session", a.ID, "error", err)
		}
	}
	d.cleanUpAfterSessions(left, workspaces)
	if failedDelay > 0 && d.tasks != nil {
		if err := d.tasks.archiveFailedTasks(now, failedDelay); err != nil {
			d.logger().Warn("archive failed sessionless tasks", "error", err)
		}
	}
	if delay > 0 || failedDelay > 0 {
		return d.cleanUpFinished(ctx, now)
	}
	return nil
}

func prRefClosedOrMerged(refs []protocol.SessionPRRef, url string) bool {
	if url == "" {
		return false
	}
	for _, r := range refs {
		if r.URL != url || r.Status == nil {
			continue
		}
		if strings.EqualFold(r.Status.State, "merged") || strings.EqualFold(r.Status.State, "closed") {
			return true
		}
	}
	return false
}

// failedSessionOpenPR returns KeepOpenPR when a failed session has an open or draft pull request on its workspace checkout or among the PRs it created.
func (d *Daemon) failedSessionOpenPR(a protocol.SessionSnapshot, ws protocol.Workspace, merged, refs []protocol.SessionPRRef) *protocol.SessionKept {
	if pr := cleanupStoredPR(ws); pr != nil && ws.ID != "" && samePath(a.Cwd, ws.Cwd) {
		switch strings.ToLower(pr.State) {
		case "open", "draft":
			if !prRefClosedOrMerged(refs, pr.URL) {
				return &protocol.SessionKept{Cause: protocol.KeepOpenPR, PullRequest: pr.Number}
			}
		}
	}
	for _, r := range refs {
		if r.Origin != protocol.SessionPRRefCreated || r.Status == nil {
			continue
		}
		if slices.ContainsFunc(merged, func(m protocol.SessionPRRef) bool { return m.URL == r.URL }) {
			continue
		}
		switch strings.ToLower(r.Status.State) {
		case "open", "draft":
			number, _ := strconv.Atoi(path.Base(r.URL))
			return &protocol.SessionKept{Cause: protocol.KeepOpenPR, PullRequest: number}
		}
	}
	return nil
}

// workMerged returns the pull requests that session a opened when they prove its work to be done: at least one is merged, none is open, and the session did not stop in the middle of something. The merged ones come in the order they were opened.
func (d *Daemon) workMerged(a protocol.SessionSnapshot) []protocol.SessionPRRef {
	reported := ""
	if p := a.Progress; p != nil {
		if p.Phase != "" && p.Phase != protocol.PhaseDone {
			return nil
		}
		reported = p.PullRequest
	}
	refs, err := d.store.ListSessionPRRefs(a.ID)
	if err != nil {
		return nil
	}
	if reported != "" && !slices.ContainsFunc(refs, func(r protocol.SessionPRRef) bool { return r.URL == reported }) {
		// Its state is read in the background, for the next pass.
		d.cr.followOpenedChangeRequest(a.ID, reported)
		return nil
	}
	var merged []protocol.SessionPRRef
	for _, r := range refs {
		if r.Origin != protocol.SessionPRRefCreated && r.URL != reported {
			continue
		}
		switch {
		case r.Status == nil:
			return nil
		case strings.EqualFold(r.Status.State, "merged"):
			merged = append(merged, r)
		case !strings.EqualFold(r.Status.State, "closed"):
			return nil
		}
	}
	if len(merged) > 0 {
		// One whose link is damaged may still be open.
		if unreadable, err := d.store.UnreadableSessionPRRefs(a.ID); err != nil || len(unreadable) > 0 {
			return nil
		}
	}
	return merged
}

// cleanUpAfterSessions removes the worktrees that the last session just left, by the rules of a merge. left has their folders by workspace.
func (d *Daemon) cleanUpAfterSessions(left map[string]string, workspaces map[string]protocol.Workspace) {
	for _, a := range d.sessions.List("", false) {
		delete(left, a.WorkspaceID)
	}
	for id, cwd := range left {
		ws := workspaces[id]
		if pr := cleanupStoredPR(ws); ws.Kind == protocol.WorkspaceKindWorktree && !ws.Archived && pr != nil && strings.EqualFold(pr.State, "merged") {
			go d.cleanUpMerged(cwd, *pr)
		}
	}
}

// cleanUpFinished removes the worktrees whose last session was archived because it was over, by the rules of workspace cleanup, and first ends the programs these sessions left running there, unless leftProgramsEnd says that they go on. The programs of sessions that only their work keeps in the list end too. A worktree that has to stay is looked at again in the next pass, so nothing is lost when the daemon stops in between.
func (d *Daemon) cleanUpFinished(ctx context.Context, now time.Time) error {
	cc, err := d.loadCleanupContext()
	if err != nil {
		return err
	}
	list := d.sessions.List("", true)
	// kept has the workspaces whose open sessions are all kept for their work alone.
	kept := map[string]bool{}
	for _, a := range list {
		if a.Archived || a.SideChatOf != "" {
			continue
		}
		others, seen := kept[a.WorkspaceID]
		kept[a.WorkspaceID] = (others || !seen) && a.Finish != nil && a.Finish.Kept != nil
	}
	sessions := map[string][]string{}
	for _, a := range list {
		if kept[a.WorkspaceID] || cc.wsRuntime[a.WorkspaceID].finished() {
			sessions[a.WorkspaceID] = append(sessions[a.WorkspaceID], a.ID)
		}
	}
	var ids []string
	for _, ws := range cc.active {
		if len(sessions[ws.ID]) == 0 || ws.Kind != protocol.WorkspaceKindWorktree || ws.Pinned || !isDir(ws.Cwd) || samePath(cc.projects[ws.ProjectID].Path, ws.Cwd) {
			continue
		}
		if _, source := cc.rules(ws); source == protocol.CleanupPolicyProjectOff {
			continue
		}
		if !kept[ws.ID] {
			ids = append(ids, ws.ID)
		}
		mode := cleanupMode{now: now, programs: true}
		evalCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		in, v, _ := d.evaluateWorkspace(evalCtx, cc, ws, mode, mode.time())
		cancel()
		if ctx.Err() != nil {
			// Git was interrupted, which says nothing about the work.
			return ctx.Err()
		}
		if !leftProgramsEnd(in, v) {
			continue
		}
		ended, err := resources.EndLeftBehind(ctx, ws.Cwd, session.EnvSessionID, sessions[ws.ID])
		if err != nil {
			d.logger().Warn("end what a finished session left running", "workspace", ws.ID, "error", err)
		}
		if len(ended) > 0 {
			d.logger().Info("ended what a finished session left running", "workspace", ws.ID, "programs", ended)
		}
	}
	if len(ids) == 0 {
		return ctx.Err()
	}
	if _, err := d.cleanUpWorkspaces(ctx, protocol.CleanupTriggerFinished, ids, cleanupMode{now: now}); err != nil && !errors.Is(err, errCleanupRunning) {
		return err
	}
	return nil
}

// recheckMost is how many sessions one pass asks again, so that a host with many old waits does not start them all at once.
const recheckMost = 3

// reconcileStaleWaits clears expired permission marks with no open requests and settles stale waiting_input sessions that have no pending question or active need.
func (d *Daemon) reconcileStaleWaits(ctx context.Context, now time.Time) error {
	staleAfter, err := d.cfgMgr.Config().ArchiveFinishedDelay()
	if err != nil {
		return err
	}
	// With archive_finished_after off nothing is put away, and only what is stale is cleared.
	archives := staleAfter > 0
	if !archives {
		staleAfter = session.StaleWaitingInputAfter
	}
	sessions := d.sessions.List("", false)
	var (
		loadedUsage bool
		workspaces  map[string]protocol.Workspace
		inUse       map[string]bool
	)
	loadUsage := func() error {
		if loadedUsage {
			return nil
		}
		list, err := d.store.ListWorkspaces(true)
		if err != nil {
			return err
		}
		workspaces = make(map[string]protocol.Workspace, len(list))
		for _, ws := range list {
			workspaces[ws.ID] = ws
		}
		inUse, err = d.sessionsInUse(sessions, now.Add(-staleAfter))
		if err != nil {
			return err
		}
		loadedUsage = true
		return nil
	}
	for _, a := range sessions {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if expired, err := d.sessions.ExpireRequest(a.ID); err != nil {
			d.logger().Warn("take back an old request", "session", a.ID, "error", err)
		} else if expired {
			d.logger().Info("took back a request that is no longer open", "session", a.ID)
			if updated, ok := d.sessions.Get(a.ID); ok {
				a = updated
			}
		}
		if protocol.SessionHookState(a) != protocol.HookStateWaitingInput {
			continue
		}
		archiveUnused := false
		if archives && a.LastSequence == 0 && archivableSession(a) {
			ref := a.UpdatedAt
			if ref.IsZero() {
				ref = a.CreatedAt
			}
			if !ref.IsZero() && now.Sub(ref) >= staleAfter {
				if err := loadUsage(); err != nil {
					return err
				}
				ws, known := workspaces[a.WorkspaceID]
				archiveUnused = !inUse[a.ID] && (!known || ws.Archived || (!ws.Pinned && ws.SnoozedUntil == nil))
			}
		}
		if settled, err := d.sessions.ReconcileStaleWaitingInput(a.ID, now, staleAfter, archiveUnused); err != nil {
			d.logger().Warn("reconcile stale waiting_input session", "session", a.ID, "error", err)
		} else if settled {
			d.logger().Info("reconciled stale waiting_input session", "session", a.ID)
		}
	}
	return nil
}

// recheckWaits asks the sessions that have waited for an answer for recheck_needs_after whether they still need one, and takes back the mark of a permission that is no longer asked for. Bots and what is pinned to a later time are left alone.
func (d *Daemon) recheckWaits(ctx context.Context, now time.Time) error {
	if err := d.reconcileStaleWaits(ctx, now); err != nil {
		return err
	}
	delay, err := d.cfgMgr.Config().RecheckNeedsDelay()
	if err != nil {
		return err
	}
	if delay == 0 {
		return nil
	}
	asked := 0
	for _, a := range d.sessions.List("", false) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if asked >= recheckMost || a.SideChatOf != "" || a.Labels["kaji.bot_id"] != "" || a.Labels["kaji.bot_role"] != "" {
			continue
		}
		if ws, ok, err := d.store.GetWorkspace(a.WorkspaceID); err == nil && ok && (ws.Archived || ws.SnoozedUntil != nil) {
			continue
		}
		var merged []string
		if refs, err := d.store.ListSessionPRRefs(a.ID); err == nil {
			for _, r := range refs {
				if r.Origin == protocol.SessionPRRefCreated && r.Status != nil && strings.EqualFold(r.Status.State, "merged") {
					merged = append(merged, r.URL)
				}
			}
		}
		did, err := d.sessions.Recheck(a.ID, now, delay, merged)
		if err != nil {
			d.logger().Warn("check an old wait again", "session", a.ID, "error", err)
		}
		if did {
			asked++
			d.logger().Info("asked a session whether it still waits", "session", a.ID)
		}
	}
	return nil
}

// archivableSession reports whether a finished session is one that is over once it is done. A side chat goes with the session it is beside, a goal that goes on brings its session back, and standing bot sessions (home, group, incoming, project, studio) hold on to their sessions between pieces of work, whereas one-shot bot workers and ephemeral look-around scans can be archived once finished.
func archivableSession(a protocol.SessionSnapshot) bool {
	goesOn := a.Goal != nil && (a.Goal.Status == protocol.GoalActive || a.Goal.Status == protocol.GoalUsageLimited)
	role := a.Labels["kaji.bot_role"]
	ephemeralBot := role == "worker" || role == "look_around"
	standingBot := !ephemeralBot && (a.Labels["kaji.bot_id"] != "" || role != "")
	return a.SideChatOf == "" && !goesOn && !standingBot
}

// sessionsInUse are the sessions something will come back to: another session, a schedule, a workflow run or a side chat that was used after since.
func (d *Daemon) sessionsInUse(sessions []protocol.SessionSnapshot, since time.Time) (map[string]bool, error) {
	out, err := d.sessions.NeededSessions()
	if err != nil {
		return nil, err
	}
	schedules, err := d.store.ListSchedules()
	if err != nil {
		return nil, err
	}
	for _, sc := range schedules {
		if !sc.Completed {
			out[sc.SessionInUse()] = true
		}
	}
	unfinished, err := d.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		return nil, err
	}
	runs := make(map[string]bool, len(unfinished))
	for _, r := range unfinished {
		runs[r.ID] = true
	}
	for _, a := range sessions {
		if runs[a.Labels[workflows.LabelWorkflowRun]] {
			out[a.ID] = true
		}
		// A side chat nobody wrote to does not count.
		if a.SideChatOf != "" && a.LastSequence > 0 && (a.Finish == nil || a.Finish.At.After(since)) {
			out[a.SideChatOf] = true
		}
	}
	return out, nil
}

// sessionKept returns the work in the session's folders that is easy to forget once the session is archived, or nil. ws is its workspace, if it still exists; merged are its merged pull requests, and seen holds what was found in a folder already.
func (d *Daemon) sessionKept(ctx context.Context, a protocol.SessionSnapshot, ws protocol.Workspace, merged []protocol.SessionPRRef, seen map[string]*protocol.SessionKept) *protocol.SessionKept {
	dirs := []string{a.Cwd}
	if a.WorkFolder != "" && !samePath(a.WorkFolder, a.Cwd) {
		dirs = append(dirs, a.WorkFolder)
	}
	own := ws.ID != "" && samePath(a.Cwd, ws.Cwd)
	if own {
		for _, rel := range ws.RepositoryWorktrees {
			dirs = append(dirs, filepath.Join(ws.Cwd, filepath.FromSlash(rel)))
		}
	}
	for i, dir := range dirs {
		if dir == "" {
			continue
		}
		key := ws.ID + "\x00" + dir
		for _, r := range merged {
			key += "\x00" + r.URL
		}
		kept, ok := seen[key]
		if !ok {
			var base string
			var pr *protocol.PullRequestInfo
			if i == 0 && own {
				base, pr = ws.BaseBranch, cleanupStoredPR(ws)
			}
			if pr == nil && len(merged) > 0 {
				pr = d.mergedAt(ctx, dir, merged)
			}
			// A folder that went with its workspace has nothing left to look after.
			gone := !isDir(dir) && (ws.ID == "" || ws.Archived)
			if !gone {
				kept = d.unfinishedWork(ctx, dir, base, pr)
			}
			seen[key] = kept
		}
		if kept != nil {
			return kept
		}
	}
	return nil
}

// mergedAt returns the one of the merged pull requests whose last commit is checked out in dir, nil for none. A squash merge leaves such a commit in no branch.
func (d *Daemon) mergedAt(ctx context.Context, dir string, merged []protocol.SessionPRRef) *protocol.PullRequestInfo {
	if !isDir(dir) || !d.git.IsGitRepo(ctx, dir) {
		return nil
	}
	head := d.cleanupGitState(ctx, dir, "", nil).Status.HeadSHA
	for _, r := range merged {
		if head != "" && r.Status.HeadSha == head {
			number, _ := strconv.Atoi(path.Base(r.URL))
			return &protocol.PullRequestInfo{Number: number, State: "merged", URL: r.URL, HeadSHA: head}
		}
	}
	return nil
}

// unfinishedWork returns what the checkout in dir has that is not in its base branch, or nil. Outside a repository nothing says what is finished, so nothing is kept.
func (d *Daemon) unfinishedWork(ctx context.Context, dir, base string, pr *protocol.PullRequestInfo) *protocol.SessionKept {
	if !isDir(dir) {
		return &protocol.SessionKept{Cause: protocol.KeepGitUnknown}
	}
	if !d.git.IsGitRepo(ctx, dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return &protocol.SessionKept{Cause: protocol.KeepGitUnknown}
		}
		return nil
	}
	st := d.cleanupGitState(ctx, dir, base, pr)
	prState := ""
	if pr != nil {
		prState = strings.ToLower(pr.State)
	}
	unpushed := st.Unpushed
	if st.Known && !st.Status.Dirty && (prState != "merged" || pr.HeadSHA != st.Status.HeadSHA) {
		// Cleanup counts what is on the local base branch as safe. A session that committed there, or merged into it, has still pushed nothing.
		n, err := d.git.UnpublishedCommits(ctx, dir, base)
		if err != nil {
			return &protocol.SessionKept{Cause: protocol.KeepGitUnknown}
		}
		unpushed = max(unpushed, n)
	}
	switch {
	case !st.Known:
		return &protocol.SessionKept{Cause: protocol.KeepGitUnknown}
	case st.Status.Dirty:
		return &protocol.SessionKept{Cause: protocol.KeepUncommitted}
	case unpushed > 0:
		return &protocol.SessionKept{Cause: protocol.KeepUnpushed, Commits: unpushed}
	case prState == "open", prState == "draft":
		return &protocol.SessionKept{Cause: protocol.KeepOpenPR, PullRequest: pr.Number}
	case prState == "closed", prState == "merged" && (pr.HeadSHA == "" || pr.HeadSHA == st.Status.HeadSHA):
		return nil
	}
	branch, head := st.Status.Branch, st.Status.HeadSHA
	if base == "" {
		base = d.git.DefaultBranch(ctx, dir)
	}
	if branch == "" || branch == "(detached)" || branch == base || head == "" || d.git.BranchContains(ctx, dir, base, head) || d.git.LandedIn(ctx, dir, head, base) {
		return nil
	}
	return &protocol.SessionKept{Cause: protocol.KeepUnmerged, Branch: branch}
}
