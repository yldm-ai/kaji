package state

import (
	"cmp"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// PetMood is what the desktop pet acts out, one reading of every session the app knows.
type PetMood int

const (
	// PetIdle is nothing running and nothing unread.
	PetIdle PetMood = iota
	// PetWorking is a session running its turn.
	PetWorking
	// PetWaiting is a permission prompt, a question or a plan waiting for the user.
	PetWaiting
	// PetDone is an unread finish.
	PetDone
	// PetFailed is an unread error, or a turn a usage limit stopped.
	PetFailed
)

// petFresh is how long an unread finish or error covers the sessions that still run. After it the pet works along with them again, and shows what is unread once they rest.
const petFresh = 2 * time.Minute

// PetSession is the place a click on the pet opens: a top-level session and its workspace, on a remote host or, with no HostID, on the active one.
type PetSession struct {
	HostID, WorkspaceID, SessionID string
	// Title is the session's, or its workspace's while it has none.
	Title string
	Kind  AttentionKind
}

// PetStatus is what the pet shows. Target is the session behind it: the one the user has to answer or read, else the last active one, the zero one when there is no workspace at all. Until is when the mood changes by itself, the zero time for never.
type PetStatus struct {
	Mood   PetMood
	Target PetSession
	Until  time.Time
}

// PetStatus reads the pet's status at now from the ranking the sidebar, the inbox and the Dock badge share (tracked).
func (s *AppState) PetStatus(now time.Time) PetStatus {
	return petStatus(s.petHosts(), now)
}

// petHosts are the hosts the pet speaks for, the active one first and with no ID (tracked).
func (s *AppState) petHosts() []RemoteHost {
	return reachableHosts(RemoteHost{Workspaces: s.Workspaces.Get(), Sessions: s.Sessions.Get()}, s.RemoteHosts(), !s.LostAt.Get().IsZero())
}

// reachableHosts leaves out what nobody can vouch for: a host the app lost keeps its last lists, whose sessions may have finished long ago. Of a lost active host the workspaces stay, as a click still opens the last one, and the hosts reached through it go too.
func reachableHosts(active RemoteHost, remote []RemoteHost, lost bool) []RemoteHost {
	if lost {
		active.Sessions = nil
	}
	out := []RemoteHost{active}
	for _, h := range remote {
		if h.Status != RemoteOffline && (!lost || !h.Hub) {
			out = append(out, h)
		}
	}
	return out
}

func petStatus(hosts []RemoteHost, now time.Time) PetStatus {
	ranked := RankAllWorkspaces(false, nil, nil, hosts, now)
	unread := len(ranked) > 0 && ranked[0].Kind.NeedsUser()
	if unread && petMood(ranked[0].Kind) == PetWaiting {
		return PetStatus{Mood: PetWaiting, Target: petSessionOf(ranked[0])}
	}
	busy := petSessions(hosts, now)
	working := slices.IndexFunc(busy, func(a PetSession) bool { return a.Kind == AttentionWorking })
	if a, since, ok := freshUnread(hosts, now); ok {
		status := PetStatus{Mood: petMood(a.Kind), Target: a, Until: since.Add(petFresh)}
		if working < 0 && a == petSessionOf(ranked[0]) {
			status.Until = time.Time{}
		}
		return status
	}
	if working >= 0 {
		return PetStatus{Mood: PetWorking, Target: busy[working]}
	}
	if unread {
		return PetStatus{Mood: petMood(ranked[0].Kind), Target: petSessionOf(ranked[0])}
	}
	for _, r := range ranked {
		if r.Kind == AttentionIdle && !r.Workspace.Archived {
			return PetStatus{Target: petSessionOf(r)}
		}
	}
	return PetStatus{}
}

// freshUnread is the error or finish of the last petFresh to show, and since when it is unread: errors first, and the longest unread of a kind. It looks at the sessions, as the ranking has one kind for a workspace and an old error there would hide what another of its sessions just finished.
func freshUnread(hosts []RemoteHost, now time.Time) (fresh PetSession, since time.Time, ok bool) {
	bestHost, bestWS := -1, -1
	for hi := range hosts {
		h := &hosts[hi]
		if len(h.Workspaces) == 0 || len(h.Sessions) == 0 {
			continue
		}
		// Quick pointer scan to avoid map allocations when no session has a fresh finish or error.
		hasCandidate := false
		needLive := false
		for i := range h.Sessions {
			a := &h.Sessions[i]
			if a.Archived {
				continue
			}
			k := sessionAttentionPtr(a)
			if mood := petMood(k); mood != PetFailed && mood != PetDone {
				continue
			}
			if !now.Before(waitingSincePtr(a).Add(petFresh)) {
				continue
			}
			hasCandidate = true
			if a.ParentSessionID != "" {
				needLive = true
			}
		}
		if !hasCandidate {
			continue
		}
		wsByID := make(map[string]int, len(h.Workspaces))
		for wi := range h.Workspaces {
			w := &h.Workspaces[wi]
			if !w.Archived && !w.IsSnoozed(now) {
				if _, dup := wsByID[w.ID]; !dup {
					wsByID[w.ID] = wi
				}
			}
		}
		if len(wsByID) == 0 {
			continue
		}
		var liveIdx map[string]int
		if needLive {
			liveIdx = make(map[string]int, len(h.Sessions))
			for i := range h.Sessions {
				if !h.Sessions[i].Archived {
					liveIdx[h.Sessions[i].ID] = i
				}
			}
		}
		for i := range h.Sessions {
			a := &h.Sessions[i]
			if a.Archived {
				continue
			}
			wi, open := wsByID[a.WorkspaceID]
			if !open {
				continue
			}
			k := sessionAttentionPtr(a)
			if mood := petMood(k); mood != PetFailed && mood != PetDone {
				continue
			}
			at := waitingSincePtr(a)
			if !now.Before(at.Add(petFresh)) {
				continue
			}
			better := !ok || k < fresh.Kind
			if !better && k == fresh.Kind {
				if at.Before(since) {
					better = true
				} else if at.Equal(since) && hi == bestHost && wi < bestWS {
					better = true
				}
			}
			if better {
				top := a
				if a.ParentSessionID != "" {
					top = &h.Sessions[topSessionIndex(h.Sessions, liveIdx, a.WorkspaceID, i)]
				}
				w := &h.Workspaces[wi]
				fresh = PetSession{HostID: h.ID, WorkspaceID: w.ID, SessionID: top.ID, Title: cmp.Or(top.Title, w.Title), Kind: k}
				since, ok, bestHost, bestWS = at, true, hi, wi
			}
		}
	}
	return fresh, since, ok
}

func petMood(k AttentionKind) PetMood {
	switch k {
	case AttentionPermission, AttentionQuestion:
		return PetWaiting
	case AttentionFailed:
		return PetFailed
	case AttentionReady:
		return PetDone
	case AttentionWorking, AttentionUsageLimited:
		return PetWorking
	case AttentionSnoozed, AttentionIdle:
		return PetIdle
	}
	return PetIdle
}

func petSessionOf(r RankedWorkspace) PetSession {
	return PetSession{HostID: r.HostID, WorkspaceID: r.Workspace.ID, SessionID: r.Top.ID, Title: cmp.Or(r.Top.Title, r.Workspace.Title), Kind: r.Kind}
}

// PetSessions are the sessions in the middle of a turn, which the pet's menu lists: those waiting for the user first, then those working, the most recently active first within a workspace (tracked).
func (s *AppState) PetSessions(now time.Time) []PetSession {
	return petSessions(s.petHosts(), now)
}

func petSessions(hosts []RemoteHost, now time.Time) []PetSession {
	type busyTop struct {
		wsIdx   int
		topIdx  int
		kind    AttentionKind
		updated time.Time
	}
	type busyKey struct {
		wsIdx int
		topID string
	}
	var out []PetSession
	var busyIdxBuf [32]int
	var busyKindBuf [32]AttentionKind
	for hi := range hosts {
		h := &hosts[hi]
		if len(h.Workspaces) == 0 || len(h.Sessions) == 0 {
			continue
		}
		busyIdx := busyIdxBuf[:0]
		busyKinds := busyKindBuf[:0]
		needLive := false
		for i := range h.Sessions {
			a := &h.Sessions[i]
			if a.Archived {
				continue
			}
			k := sessionAttentionPtr(a)
			if k == AttentionUsageLimited {
				// It goes on by itself, as work does.
				k = AttentionWorking
			}
			if k > AttentionQuestion && k != AttentionWorking {
				continue
			}
			busyIdx = append(busyIdx, i)
			busyKinds = append(busyKinds, k)
			if a.ParentSessionID != "" {
				needLive = true
			}
		}
		if len(busyIdx) == 0 {
			continue
		}
		wsByID := make(map[string]int, len(h.Workspaces))
		for wi := range h.Workspaces {
			w := &h.Workspaces[wi]
			if !w.Archived && !w.IsSnoozed(now) {
				if _, dup := wsByID[w.ID]; !dup {
					wsByID[w.ID] = wi
				}
			}
		}
		if len(wsByID) == 0 {
			continue
		}
		var liveIdx map[string]int
		if needLive {
			liveIdx = make(map[string]int, len(h.Sessions))
			for i := range h.Sessions {
				if !h.Sessions[i].Archived {
					liveIdx[h.Sessions[i].ID] = i
				}
			}
		}
		tops := make([]busyTop, 0, len(busyIdx))
		seen := make(map[busyKey]int, len(busyIdx))
		for bi, si := range busyIdx {
			a := &h.Sessions[si]
			wi, open := wsByID[a.WorkspaceID]
			if !open {
				continue
			}
			topI := si
			if a.ParentSessionID != "" {
				topI = topSessionIndex(h.Sessions, liveIdx, a.WorkspaceID, si)
			}
			top := &h.Sessions[topI]
			bk := busyKey{wsIdx: wi, topID: top.ID}
			if pos, dup := seen[bk]; dup {
				if busyKinds[bi] < tops[pos].kind {
					tops[pos].kind = busyKinds[bi]
				}
				continue
			}
			seen[bk] = len(tops)
			tops = append(tops, busyTop{wsIdx: wi, topIdx: topI, kind: busyKinds[bi], updated: top.UpdatedAt})
		}
		if len(tops) == 0 {
			continue
		}
		if len(tops) > 1 {
			slices.SortStableFunc(tops, func(a, b busyTop) int {
				if a.wsIdx != b.wsIdx {
					return cmp.Compare(a.wsIdx, b.wsIdx)
				}
				return b.updated.Compare(a.updated)
			})
		}
		for i := range tops {
			t := &tops[i]
			w := &h.Workspaces[t.wsIdx]
			a := &h.Sessions[t.topIdx]
			out = append(out, PetSession{
				HostID:      h.ID,
				WorkspaceID: w.ID,
				SessionID:   a.ID,
				Title:       cmp.Or(a.Title, w.Title),
				Kind:        t.kind,
			})
		}
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b PetSession) int { return cmp.Compare(a.Kind, b.Kind) })
	}
	return out
}

// OpenPetSession opens a, on its chat with the attention slot asked to take focus when it waits for the user, and then calls opened. A remote host's session opens once the app has switched to that host, and a session that is gone by then leaves its workspace. The zero session opens nothing.
func (s *AppState) OpenPetSession(a PetSession, opened func()) {
	open := func(wsID string) {
		if a.SessionID == "" || !s.OpenSession(a.SessionID) {
			s.OpenAttention(wsID)
		} else if a.Kind.NeedsUser() {
			s.Shell.FocusAttentionSlot.Set(true)
		}
		opened()
	}
	switch {
	case a.WorkspaceID == "":
	case a.HostID != "":
		s.openOnRemoteHost(a.HostID, a.WorkspaceID, open)
	default:
		open(a.WorkspaceID)
	}
}

// PetPlace is where the pet's window stands, its top left corner in desktop screen points; the zero value is the pet's own corner of the screen.
type PetPlace struct {
	X, Y  core.Points
	Moved bool
}
