package state

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type liveSessionsScratch struct {
	wsFlags map[string]uint8
	liveIdx map[string]int
	at      map[string]int
	wsOwner map[string]int
}

var liveSessionsScratchPool = sync.Pool{
	New: func() any {
		return &liveSessionsScratch{
			wsFlags: make(map[string]uint8, 32),
			liveIdx: make(map[string]int, 128),
			at:      make(map[string]int, 32),
			wsOwner: make(map[string]int, 32),
		}
	},
}

// liveTitleRunes bounds a title, as ActivityKit refuses content past 4 KB.
const liveTitleRunes = 48

// liveSession is a conversation as the Live Activity and the widgets list it: the most urgent state among a top-level session and those working under it.
type liveSession struct {
	// ServerID and ID name the conversation a tap opens.
	ServerID, ID string
	// Title names the conversation as the app's own lists do, and a session under it that asks by its own title.
	Title string
	// WorkspaceID is where the conversation is.
	WorkspaceID string
	Kind        AttentionKind
	// Since is when the state began: the request was asked, or the turn started. It is zero when the computer does not say.
	Since time.Time
	// Confirmed is when the session's computer last told that this is so.
	Confirmed time.Time
	Muted     bool
	// Asker is the session that carries the state, which may be a child of ID; its pending permission is what an answer names.
	Asker  protocol.SessionSnapshot
	Answer livePhase
}

func (a liveSession) key() string { return RemoteHostKey(a.ServerID, a.ID) }

// active reports whether the session keeps an activity going: it works, or it waits for an answer to go on.
func (a liveSession) active() bool {
	return a.Kind == AttentionPermission || a.Kind == AttentionQuestion || a.Kind == AttentionWorking
}

// timer is what the running clock of a counts from, zero for none. A computer's clock may run ahead, and a timer counts down to a time that has not come.
func (a liveSession) timer(now time.Time) time.Time {
	switch {
	case !a.active():
		return time.Time{}
	case a.Since.After(now):
		return now
	}
	return a.Since
}

// liveSessionsOf lists the conversations of one host that are not idle, unsorted. A snoozed or archived workspace has none: the user put it away.
func liveSessionsOf(serverID string, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time) []liveSession {
	if len(sessions) == 0 {
		return nil
	}
	const (
		wsFlagMuted uint8 = 1 << iota
		wsFlagAway
	)
	sc := liveSessionsScratchPool.Get().(*liveSessionsScratch)
	wsFlagsBuilt := false
	liveIdxBuilt := false
	wsFlags := sc.wsFlags
	liveIdx := sc.liveIdx
	at := sc.at
	defer func() {
		if len(wsFlags) > 0 {
			clear(wsFlags)
		}
		if len(liveIdx) > 0 {
			clear(liveIdx)
		}
		if len(at) > 0 {
			clear(at)
		}
		if len(sc.wsOwner) > 0 {
			clear(sc.wsOwner)
		}
		liveSessionsScratchPool.Put(sc)
	}()
	var out []liveSession
	for i := range sessions {
		a := &sessions[i]
		if a.Archived {
			continue
		}
		kind := sessionAttentionPtr(a)
		if kind == AttentionIdle {
			continue
		}
		if !wsFlagsBuilt && len(workspaces) > 0 {
			wsFlagsBuilt = true
			for j := range workspaces {
				w := &workspaces[j]
				var f uint8
				if w.IsMuted(now) {
					f |= wsFlagMuted
				}
				if w.Archived || w.IsSnoozed(now) {
					f |= wsFlagAway
				}
				if f != 0 {
					wsFlags[w.ID] = f
				}
			}
		}
		var flags uint8
		if len(wsFlags) > 0 {
			flags = wsFlags[a.WorkspaceID]
		}
		if flags&wsFlagAway != 0 {
			continue
		}
		// A daemon before 0.1.0.18 does not say when a turn started, and what the app saw of it may be long after.
		var since time.Time
		switch {
		case kind == AttentionPermission && len(a.PendingPermissions) > 0 && !a.PendingPermissions[0].CreatedAt.IsZero():
			since = a.PendingPermissions[0].CreatedAt
		case kind == AttentionQuestion && len(a.PendingQuestions) > 0 && !a.PendingQuestions[0].CreatedAt.IsZero():
			since = a.PendingQuestions[0].CreatedAt
		case a.TurnStartedAt != nil:
			since = *a.TurnStartedAt
		}
		top := a
		if a.ParentSessionID != "" {
			if !liveIdxBuilt {
				liveIdxBuilt = true
				for j := range sessions {
					if !sessions[j].Archived {
						liveIdx[sessions[j].ID] = j
					}
				}
			}
			cur := i
			var visited [8]int
			visited[0] = i
			nVis := 1
			var overflow map[int]struct{}
			for {
				pid := sessions[cur].ParentSessionID
				if pid == "" {
					break
				}
				pIdx, ok := liveIdx[pid]
				if !ok {
					break
				}
				seen := false
				if overflow != nil {
					_, seen = overflow[pIdx]
					if !seen {
						overflow[pIdx] = struct{}{}
					}
				} else {
					for j := 0; j < nVis; j++ {
						if visited[j] == pIdx {
							seen = true
							break
						}
					}
					if !seen {
						if nVis < len(visited) {
							visited[nVis] = pIdx
							nVis++
						} else {
							overflow = make(map[int]struct{}, 16)
							for j := 0; j < nVis; j++ {
								overflow[visited[j]] = struct{}{}
							}
							overflow[pIdx] = struct{}{}
						}
					}
				}
				if seen {
					break
				}
				cur = pIdx
			}
			top = &sessions[cur]
		}
		if out == nil {
			out = make([]liveSession, 0, min(len(sessions), 32))
		}
		if idx, listed := at[top.ID]; !listed {
			at[top.ID] = len(out)
			out = append(out, liveSession{
				ServerID:    serverID,
				ID:          top.ID,
				WorkspaceID: top.WorkspaceID,
				Title:       liveTitleWithKind(a, top, kind),
				Kind:        kind,
				Since:       since,
				Muted:       flags&wsFlagMuted != 0 || a.IsMuted(now) || (top.ID != a.ID && top.IsMuted(now)),
				Asker:       *a,
			})
		} else if kind < out[idx].Kind || kind == out[idx].Kind && a.ID == top.ID {
			out[idx] = liveSession{
				ServerID:    serverID,
				ID:          top.ID,
				WorkspaceID: top.WorkspaceID,
				Title:       liveTitleWithKind(a, top, kind),
				Kind:        kind,
				Since:       since,
				Muted:       flags&wsFlagMuted != 0 || a.IsMuted(now) || (top.ID != a.ID && top.IsMuted(now)),
				Asker:       *a,
			}
		}
	}
	nameByWorkWith(out, workspaces, sc.wsOwner)
	return out
}

// nameByWork gives each conversation the name it has in the app's own lists, its workspace's. Several of one workspace keep their titles, which tell them apart, and so does a session under one that asks.
func nameByWork(list []liveSession, workspaces []protocol.Workspace) {
	if len(list) == 0 || len(workspaces) == 0 {
		return
	}
	sc := liveSessionsScratchPool.Get().(*liveSessionsScratch)
	defer func() {
		if len(sc.wsOwner) > 0 {
			clear(sc.wsOwner)
		}
		liveSessionsScratchPool.Put(sc)
	}()
	nameByWorkWith(list, workspaces, sc.wsOwner)
}

func nameByWorkWith(list []liveSession, workspaces []protocol.Workspace, wsOwner map[string]int) {
	if len(list) == 0 || len(workspaces) == 0 {
		return
	}
	if len(list) == 1 {
		a := &list[0]
		if a.Asker.ID != a.ID && a.Kind.NeedsUser() {
			return
		}
		for j := range workspaces {
			if w := &workspaces[j]; w.ID == a.WorkspaceID {
				if t := strings.TrimSpace(WorkTitle(*w, a.Title)); t != "" {
					a.Title = clipRunes(t, liveTitleRunes)
				}
				return
			}
		}
		return
	}
	// Track the sole session index per workspace; -2 marks a workspace with multiple distinct sessions.
	for i := range list {
		wsID := list[i].WorkspaceID
		if prev, seen := wsOwner[wsID]; !seen {
			wsOwner[wsID] = i
		} else if prev >= 0 && list[prev].ID != list[i].ID {
			wsOwner[wsID] = -2
		}
	}
	remaining := 0
	for i := range list {
		a := &list[i]
		if owner := wsOwner[a.WorkspaceID]; owner != i {
			continue
		}
		if a.Asker.ID != a.ID && a.Kind.NeedsUser() {
			wsOwner[a.WorkspaceID] = -1
			continue
		}
		remaining++
	}
	if remaining == 0 {
		return
	}
	for j := range workspaces {
		w := &workspaces[j]
		if idx, ok := wsOwner[w.ID]; ok && idx >= 0 {
			a := &list[idx]
			if t := strings.TrimSpace(WorkTitle(*w, a.Title)); t != "" {
				a.Title = clipRunes(t, liveTitleRunes)
			}
			wsOwner[w.ID] = -1
			remaining--
			if remaining == 0 {
				return
			}
		}
	}
}

// WorkTitle names what is worked on in w: its title, or session, its session's, while w still has the branch or folder it opened with as its title, which every conversation on that branch shares.
func WorkTitle(w protocol.Workspace, session string) string {
	if !w.UserTitled() && w.Title == protocol.WorkspacePlaceholderTitle(w.Branch, w.Cwd) && !protocol.IsDefaultSessionTitle(session) {
		return cmp.Or(session, w.Title)
	}
	return cmp.Or(w.Title, session)
}

// liveTitle names the session that asks, or the conversation when a child of it only works.
func liveTitle(a, top protocol.SessionSnapshot) string {
	return liveTitleWithKind(&a, &top, sessionAttentionPtr(&a))
}

func liveTitleWithKind(a, top *protocol.SessionSnapshot, kind AttentionKind) string {
	src := a
	if !kind.NeedsUser() {
		src = top
	}
	if t := strings.TrimSpace(src.Title); t != "" {
		return clipRunes(t, liveTitleRunes)
	}
	if t := strings.TrimSpace(top.Title); t != "" {
		return clipRunes(t, liveTitleRunes)
	}
	return nonEmptyString(src.Provider, "Kaji")
}

// liveHost is what the app last knew of one computer.
type liveHost struct {
	// id is the computer's saved host, or, for hub, its connected-host ID on the active daemon.
	id  string
	hub bool
	// online is whether its lists are those of a live connection.
	online     bool
	workspaces []protocol.Workspace
	sessions   []protocol.SessionSnapshot
	fetched    time.Time
	// confirmed is when the computer last told that the lists are right.
	confirmed time.Time
	// edits is AppState.lastSessionUpsert.seq when the lists were taken over, 0 for a computer that is not the active one.
	edits uint64
	// lostAt is when its connection went, zero while it is online.
	lostAt time.Time
}

// lost reports whether the connection has been gone for longer than reconnecting takes.
func (h *liveHost) lost(now time.Time) bool {
	return !h.lostAt.IsZero() && now.Sub(h.lostAt) >= liveHold
}

// syncHosts brings hosts up to date with the app's lists (tracked). A computer the app is reconnecting to, or switching away from, keeps the lists it had.
func (l *LiveState) syncHosts(now time.Time) {
	s := l.app
	connected, workspaces, sessions := s.ConnStatus.Get() == "connected", s.Workspaces.Get(), s.Sessions.Get()
	server, active := s.ServerInfo.Get().ServerID, s.ActiveHostID.Get()
	remotes := s.RemoteHosts()
	// Always read Hosts to preserve reactive signal tracking when saved hosts change.
	savedHosts := s.Hosts.Get()

	var here map[string]bool
	singleHere := ""
	markHere := func(srv string) {
		if here != nil {
			here[srv] = true
			return
		}
		if singleHere == "" || singleHere == srv {
			singleHere = srv
			return
		}
		here = make(map[string]bool, len(remotes)+2)
		here[singleHere] = true
		here[srv] = true
	}
	isHere := func(srv string) bool {
		if here != nil {
			return here[srv]
		}
		return srv != "" && srv == singleHere
	}
	note := func(server, id string, hub, online bool, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, fetched time.Time, edits uint64) {
		h := l.hosts[server]
		if h == nil {
			if !online {
				return
			}
			h = &liveHost{confirmed: now}
			l.hosts[server] = h
		}
		markHere(server)
		// Another list is word from the computer, unlike a change of status. The active computer's list is also edited in place, which edits counts.
		if online && (!sameList(h.sessions, sessions) || edits != h.edits || !fetched.Equal(h.fetched)) {
			h.confirmed = now
		}
		h.id, h.hub, h.workspaces, h.sessions, h.fetched, h.edits = id, hub, workspaces, sessions, fetched, edits
		l.setOnline(h, online, now)
	}
	if active != "" && server != "" && s.Home.directoryReady.GetUntracked() {
		note(server, active, false, connected, workspaces, sessions, time.Time{}, s.lastSessionUpsert.seq)
	}
	for _, h := range remotes {
		if h.ServerID != "" {
			note(h.ServerID, h.ID, h.Hub, h.Status == RemoteOnline, h.Workspaces, h.Sessions, h.Fetched, 0)
		}
	}
	var saved map[string]bool
	for srv, h := range l.hosts {
		if isHere(srv) {
			continue
		}
		if h.hub {
			delete(l.hosts, srv)
			continue
		}
		if saved == nil {
			saved = make(map[string]bool, len(savedHosts)+1)
			saved[active] = true
			for _, sh := range savedHosts {
				saved[sh.ID] = true
			}
		}
		if !saved[h.id] {
			delete(l.hosts, srv)
			continue
		}
		l.setOnline(h, false, now)
	}
}

func (l *LiveState) setOnline(h *liveHost, online bool, now time.Time) {
	h.online = online
	switch {
	case online:
		h.lostAt = time.Time{}
	case h.lostAt.IsZero():
		h.lostAt = now
	}
}

// sameList reports whether a and b are the same slice.
func sameList(a, b []protocol.SessionSnapshot) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// sortLive orders conversations as sortRanked orders workspaces: by urgency, the longest waiting first, and among the working the latest started first.
func sortLive(list []liveSession) {
	n := len(list)
	if n <= 1 {
		return
	}
	type liveSortKey struct {
		idx  int
		kind AttentionKind
		sec  int64
		nsec int32
	}
	var stackBuf [64]liveSortKey
	var keys []liveSortKey
	if n <= len(stackBuf) {
		keys = stackBuf[:n]
	} else {
		keys = make([]liveSortKey, n)
	}
	for i := range list {
		t := list[i].Since
		keys[i] = liveSortKey{idx: i, kind: list[i].Kind, sec: t.Unix(), nsec: int32(t.Nanosecond())}
	}
	slices.SortStableFunc(keys, func(a, b liveSortKey) int {
		if a.kind != b.kind {
			return int(a.kind) - int(b.kind)
		}
		if a.kind.NeedsUser() {
			if a.sec != b.sec {
				if a.sec < b.sec {
					return -1
				}
				return 1
			}
			if a.nsec != b.nsec {
				if a.nsec < b.nsec {
					return -1
				}
				return 1
			}
			return 0
		}
		if a.sec != b.sec {
			if b.sec < a.sec {
				return -1
			}
			return 1
		}
		if a.nsec != b.nsec {
			if b.nsec < a.nsec {
				return -1
			}
			return 1
		}
		return 0
	})
	for i := range keys {
		if keys[i].idx < 0 || keys[i].idx == i {
			keys[i].idx = -1
			continue
		}
		tmp := list[i]
		dst := i
		for {
			src := keys[dst].idx
			keys[dst].idx = -1
			if src == i {
				list[dst] = tmp
				break
			}
			list[dst] = list[src]
			dst = src
		}
	}
}
