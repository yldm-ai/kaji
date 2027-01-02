//go:build !js

package server

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// taskLinkInterval is how often the pull requests are read that no session follows. All of GitHub is one request, so this is what it costs: 12 of the 5000 points that GraphQL gives in an hour.
	taskLinkInterval = 5 * time.Minute
	// taskLinkStart leaves the hosts time to connect after a start, as they know the state of their own pull requests.
	taskLinkStart = time.Minute
	// taskLinkLate is how long after the end of its task a host is trusted to follow a pull request: it stops when the session is deleted.
	taskLinkLate = 24 * time.Hour
	// taskLinkClosed is how often a closed one is read, which is seldom opened again.
	taskLinkClosed = time.Hour
	// maxTaskLinks bounds one round; those that waited longest come first.
	maxTaskLinks = 2 * git.MaxGitHubStates
	// maxSingleTaskLinks bounds the reads of forges that answer for one pull request at a time.
	maxSingleTaskLinks = 10
	// maxTaskLinkWait bounds the pause after failures, which doubles with each.
	maxTaskLinkWait = time.Hour
)

// taskLinks is what the control computer itself read about the pull requests of tasks that no daemon keeps up to date: those of a host that is gone, and those that somebody linked by hand.
type taskLinks struct {
	mu    sync.RWMutex
	known map[string]protocol.TaskPullRequest // by canonical URL

	// The rest belongs to readLinks.
	looked map[string]time.Time
	waits  map[string]taskLinkWait // by forge host
}

type taskLinkWait struct {
	failures int
	until    time.Time
}

// taskLinkAlone reports whether nobody but the control computer finds out where p stands.
func taskLinkAlone(r *protocol.TaskRecord, p *protocol.TaskPullRequest, now time.Time) bool {
	switch p.State {
	case "":
		return true
	case "merged", "closed":
		return false
	}
	return r.HostOffline || r.FinishedAt != nil && now.Sub(*r.FinishedAt) > taskLinkLate
}

// describe gives the records the states that were read here. A merge is final, so it counts also where the host has not seen it yet.
func (k *taskLinks) describe(records []protocol.TaskRecord, now time.Time) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if len(k.known) == 0 {
		return
	}
	for i := range records {
		r := &records[i]
		changed := false
		for n := range r.PullRequests {
			p := r.PullRequests[n]
			if p.State == "merged" {
				continue
			}
			ref, ok := protocol.ParseChangeRequestURL(p.URL)
			if !ok {
				continue
			}
			alone := taskLinkAlone(r, &p, now)
			s, ok := k.known[ref.URL]
			if !ok || !alone && s.State != "merged" {
				continue
			}
			p.State, p.Title, p.Checks, p.MergeCommit = cmp.Or(s.State, p.State), cmp.Or(s.Title, p.Title), cmp.Or(s.Checks, p.Checks), cmp.Or(s.MergeCommit, p.MergeCommit)
			if alone {
				p.Failure = s.Failure
			}
			if !changed {
				// The list is shared with the cache.
				r.PullRequests, changed = slices.Clone(r.PullRequests), true
			}
			r.PullRequests[n] = p
		}
		if !changed || !r.Merged() {
			continue
		}
		if r.Outcome == protocol.TaskFailed && (r.HostOffline || r.Status == protocol.TaskArchived) {
			// The session failed, but its work arrived.
			r.Outcome = protocol.TaskDone
		}
		r.FollowMerge(r.UpdatedAt)
	}
}

// followLinks reads the pull requests that nobody else follows until the ledger stops.
//
// Note: why the control computer reads them, and what it costs, see .agents/notes/implemented/feature/2026-12-30-the-task-board-is-the-ledger.md.
func (l *taskLedger) followLinks() {
	wait := time.NewTimer(taskLinkStart)
	defer wait.Stop()
	for {
		select {
		case <-l.stopped.Done():
			return
		case <-wait.C:
		}
		l.readLinks(time.Now())
		wait.Reset(taskLinkInterval)
	}
}

// loadLinks takes over what was read before the daemon stopped.
func (l *taskLedger) loadLinks() {
	known, err := l.d.store.TaskPullRequests()
	if err != nil {
		l.d.logger().Warn("task ledger: read pull requests", "error", err)
		known = map[string]protocol.TaskPullRequest{}
	}
	l.links.mu.Lock()
	l.links.known = known
	l.links.mu.Unlock()
}

// readLinks is one round. Only followLinks calls it, so that there is one at a time.
func (l *taskLedger) readLinks(now time.Time) {
	// The pull requests of a demonstration are made up.
	if !l.d.isControl() || l.d.opts.StudioPractice {
		return
	}
	records, _, err := l.reported()
	if err != nil {
		l.d.logger().Warn("task ledger: read records", "error", err)
		return
	}
	k := &l.links
	k.mu.RLock()
	known := maps.Clone(k.known)
	k.mu.RUnlock()
	want := map[string]protocol.ChangeRequestRef{}
	for i := range records {
		r := &records[i]
		if !r.OnBoard() {
			continue
		}
		for n := range r.PullRequests {
			if p := &r.PullRequests[n]; taskLinkAlone(r, p, now) {
				if ref, ok := protocol.ParseChangeRequestURL(p.URL); ok && known[ref.URL].State != "merged" {
					want[ref.URL] = ref
				}
			}
		}
	}
	if len(want) == 0 {
		return
	}
	found := map[string]protocol.TaskPullRequest{}
	// The host of another task may have seen the merge, which costs nothing to take over.
	for i := range records {
		for _, p := range records[i].PullRequests {
			if p.State != "merged" {
				continue
			}
			if ref, ok := protocol.ParseChangeRequestURL(p.URL); ok && want[ref.URL].URL != "" {
				found[ref.URL] = protocol.TaskPullRequest{URL: ref.URL, Number: ref.Number, State: p.State, Title: p.Title, Checks: p.Checks, MergeCommit: p.MergeCommit}
				delete(want, ref.URL)
			}
		}
	}
	closed := func(ref protocol.ChangeRequestRef) bool { return known[ref.URL].State == "closed" }
	l.askForges(want, now, closed, func(ref protocol.ChangeRequestRef, st git.GitHubState) {
		p := known[ref.URL]
		p.URL, p.Number = ref.URL, ref.Number
		if st.Err != nil {
			p.Failure = git.ClassifyForgeError(st.Err)
		} else {
			p.State, p.Title, p.Checks, p.MergeCommit, p.Failure = st.State, st.Title, st.ChecksState, st.MergeCommit, ""
		}
		found[ref.URL] = p
	})
	var news []protocol.TaskPullRequest
	for url, p := range found {
		if p != known[url] {
			news = append(news, p)
		}
	}
	if len(news) == 0 {
		return
	}
	if err := l.d.store.SaveTaskPullRequests(news); err != nil {
		l.d.logger().Warn("task ledger: save pull requests", "error", err)
		return
	}
	k.mu.Lock()
	for _, p := range news {
		k.known[p.URL] = p
	}
	k.mu.Unlock()
	l.announceBoard()
}

// askForges reads the pull requests that waited longest and tells found about each that was asked for. A forge that refuses or does not answer is left alone for a while.
func (l *taskLedger) askForges(want map[string]protocol.ChangeRequestRef, now time.Time, closed func(protocol.ChangeRequestRef) bool, found func(protocol.ChangeRequestRef, git.GitHubState)) {
	k := &l.links
	if k.looked == nil {
		k.looked, k.waits = map[string]time.Time{}, map[string]taskLinkWait{}
	}
	maps.DeleteFunc(k.looked, func(url string, _ time.Time) bool { return want[url].URL == "" })
	due := slices.SortedFunc(maps.Values(want), func(a, b protocol.ChangeRequestRef) int {
		return cmp.Or(k.looked[a.URL].Compare(k.looked[b.URL]), cmp.Compare(a.URL, b.URL))
	})
	due = slices.DeleteFunc(due, func(ref protocol.ChangeRequestRef) bool {
		return now.Before(k.waits[ref.Host].until) || closed(ref) && now.Sub(k.looked[ref.URL]) < taskLinkClosed
	})
	gitHub := map[string][]protocol.ChangeRequestRef{}
	single := 0
	for _, ref := range due[:min(len(due), maxTaskLinks)] {
		if ref.Forge == "github" {
			gitHub[ref.Host] = append(gitHub[ref.Host], ref)
			continue
		}
		if single == maxSingleTaskLinks || now.Before(k.waits[ref.Host].until) {
			continue
		}
		single++
		snap, err := l.d.git.ReadChangeRequest(l.stopped, ref.Forge, ref.URL)
		if l.stopped.Err() != nil {
			return
		}
		k.looked[ref.URL] = now
		st := git.GitHubState{State: snap.State, Title: snap.Title, ChecksState: snap.ChecksState, MergeCommit: snap.MergeCommit}
		if st.State == "" {
			st.Err = err
		}
		// One that is missing says nothing about the forge.
		if git.ClassifyForgeError(st.Err) == protocol.ForgeFailureNotFound || !l.noteForge(ref.Host, err, now) || st.State != "" {
			found(ref, st)
		}
	}
	for host, refs := range gitHub {
		for part := range slices.Chunk(refs, git.MaxGitHubStates) {
			states, err := l.d.git.ReadGitHubStates(l.stopped, host, part)
			if l.stopped.Err() != nil {
				return
			}
			limited := l.noteForge(host, err, now)
			for _, ref := range part {
				k.looked[ref.URL] = now
				if st, ok := states[ref.URL]; ok {
					found(ref, st)
				} else if !limited {
					found(ref, git.GitHubState{Err: err})
				}
			}
			if err != nil {
				break
			}
		}
	}
}

// noteForge notes how a forge answered, and reports whether it was a rate limit, which says nothing about a pull request.
func (l *taskLedger) noteForge(host string, err error, now time.Time) (limited bool) {
	w := l.links.waits[host]
	if err == nil {
		delete(l.links.waits, host)
		return false
	}
	w.failures++
	w.until = now.Add(min(taskLinkInterval<<min(w.failures, 8), maxTaskLinkWait))
	var rl *git.RateLimitError
	if limited = errors.As(err, &rl); limited {
		w.until = rl.ResetAt
	}
	l.links.waits[host] = w
	l.d.logger().Warn("task ledger: read pull requests", "host", host, "until", w.until, "error", err)
	return limited
}
