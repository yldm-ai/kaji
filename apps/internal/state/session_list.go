package state

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionListPoll is how often the shown list asks the hosts again. What the app itself follows of their sessions shows at once; this brings the archived ones and those of hosts only a control center reaches.
const sessionListPoll = time.Minute

// SessionCategory is a chip over the phone's list of sessions. Every session is in exactly one of SessionGroups, so that their counts add up to that of SessionsAll. SessionsActive is what runs, needs input or is blocked.
type SessionCategory string

const (
	SessionsAll        SessionCategory = "all"
	SessionsActive     SessionCategory = "active"
	SessionsRunning    SessionCategory = "running"
	SessionsNeedsInput SessionCategory = "needs-input"
	SessionsBlocked    SessionCategory = "blocked"
	SessionsDone       SessionCategory = "done"
	SessionsFailed     SessionCategory = "failed"
	SessionsArchived   SessionCategory = "archived"
)

// SessionGroups are the categories that a list of several is divided into, from the top.
var SessionGroups = []SessionCategory{SessionsRunning, SessionsNeedsInput, SessionsBlocked, SessionsDone, SessionsFailed, SessionsArchived}

// SessionCategories lists the chips in the order they show. The first one is chosen when the page opens.
var SessionCategories = slices.Concat([]SessionCategory{SessionsActive}, SessionGroups, []SessionCategory{SessionsAll})

// CategoryOf is the category of a session in state, one of the protocol.HookState constants. What goes on by itself counts as running, also a state that only a newer daemon knows. HookStateWaitingInput has no pending question, permission or reported need and counts as done so Needs input matches control needs-input.
func CategoryOf(state string) SessionCategory {
	switch state {
	case protocol.HookStateNeedsInput:
		return SessionsNeedsInput
	case protocol.HookStateBlocked:
		return SessionsBlocked
	case protocol.HookStateDone, protocol.HookStateClosed, protocol.HookStateWaitingInput:
		return SessionsDone
	case protocol.HookStateFailed:
		return SessionsFailed
	case protocol.HookStateArchived:
		return SessionsArchived
	}
	return SessionsRunning
}

// RunningOn counts the sessions at work on a host as the lists do, and is false while the app does not follow its sessions (tracked).
func (s *AppState) RunningOn(hostID string) (n int, ok bool) {
	list := s.Sessions.Get()
	if hostID != s.ActiveHostID.Get() {
		h, known := s.RemoteSessions.Get()[hostID]
		if !known || h.Fetched.IsZero() {
			return 0, false
		}
		list = h.Sessions
	}
	for i := range list {
		if CategoryOf(protocol.SessionHookState(list[i])) == SessionsRunning {
			n++
		}
	}
	return n, true
}

// SessionEntry is one session of the list.
type SessionEntry struct {
	// ServerID is the daemon that has the session, and HostName what the user calls it.
	ServerID, HostName string
	ID, Title          string
	Provider           string
	// State is one of the protocol.HookState constants, the last known one while Offline.
	State   string
	Updated time.Time
	Offline bool
	// Away says that the host itself is away, and not only the app's connection to the active one: no answer reaches the session.
	Away bool
	// Known says that the app has a connection of its own to the host, or one through the active host, so that it can open the session.
	Known bool
}

// Key tells the entry from those of other hosts.
func (e SessionEntry) Key() string { return e.ServerID + "/" + e.ID }

// Category is the group of the entry. One that asks on a host that is away is blocked, as the control center leaves it out of needsInput.
func (e SessionEntry) Category() SessionCategory {
	if c := CategoryOf(e.State); c != SessionsNeedsInput || !e.Away {
		return c
	}
	return SessionsBlocked
}

// NeedsSomebody reports whether the entry waits for an answer or is blocked.
func (e SessionEntry) NeedsSomebody() bool {
	return e.In(SessionsNeedsInput) || e.In(SessionsBlocked)
}

// In reports whether the entry shows under c.
func (e SessionEntry) In(c SessionCategory) bool {
	own := e.Category()
	return c == SessionsAll || c == own || c == SessionsActive && (own == SessionsRunning || own == SessionsNeedsInput || own == SessionsBlocked)
}

// CountSessions is how many entries show under each category.
func CountSessions(list []SessionEntry) map[SessionCategory]int {
	out := map[SessionCategory]int{SessionsAll: len(list)}
	for _, e := range list {
		out[e.Category()]++
	}
	out[SessionsActive] = out[SessionsRunning] + out[SessionsNeedsInput] + out[SessionsBlocked]
	return out
}

// sessionSource is a host the app reaches: what it follows of the host's sessions, and what the host last answered to control.sessions.request, which from a control center covers its hosts too.
type sessionSource struct {
	workspace      string
	serverID, name string
	offline        bool
	// away says that the host itself is, and not only the app's connection to the active one.
	away bool
	// unasked marks a host that cannot be asked until the active one has listed it (AppState.asks).
	unasked  bool
	sessions []protocol.SessionSnapshot
	reports  []protocol.ControlSessionReport
}

// entry is the session a of the source as the app follows it.
func (s *sessionSource) entry(a *protocol.SessionSnapshot) SessionEntry {
	return SessionEntry{ServerID: s.serverID, HostName: s.name, ID: a.ID, Title: a.Title, Provider: a.Provider, State: protocol.SessionHookState(*a), Updated: a.UpdatedAt, Offline: s.offline, Away: s.away}
}

type sessionMergeKey struct {
	serverID string
	id       string
}

// mergeSessions lists each session of the sources once, the one that changed last first. What a reachable host says goes before what is remembered of it, then the newer record, then the app's own.
func mergeSessions(sources []sessionSource) []SessionEntry {
	known := make(map[string]sessionSource, len(sources))
	total := 0
	for i := range sources {
		known[sources[i].serverID] = sources[i]
		total += len(sources[i].reports) + len(sources[i].sessions)
	}
	byKey := make(map[sessionMergeKey]SessionEntry, total)
	add := func(e SessionEntry) {
		k := sessionMergeKey{serverID: e.ServerID, id: e.ID}
		if have, ok := byKey[k]; ok && (e.Offline && !have.Offline || e.Offline == have.Offline && have.Updated.After(e.Updated)) {
			return
		}
		byKey[k] = e
	}
	for si := range sources {
		s := &sources[si]
		for i := range s.reports {
			r := &s.reports[i]
			if s.workspace != "" && (r.WorkspaceID != s.workspace || r.HostID != "" || r.ServerID != "" && r.ServerID != s.serverID) {
				continue
			}
			e := SessionEntry{ServerID: cmp.Or(r.ServerID, s.serverID), HostName: r.HostName, ID: r.SessionID, Title: r.Title, Provider: r.Provider, State: r.State, Offline: r.HostOffline || s.offline, Away: r.HostOffline || s.away}
			switch {
			case r.UpdatedAt != nil:
				e.Updated = *r.UpdatedAt
			case r.LastActivityAt != nil:
				e.Updated = *r.LastActivityAt
			case r.ProgressAt != nil:
				e.Updated = *r.ProgressAt
			}
			add(e)
		}
	}
	for si := range sources {
		s := &sources[si]
		for i := range s.sessions {
			a := &s.sessions[i]
			if s.workspace != "" && a.WorkspaceID != s.workspace {
				continue
			}
			add(s.entry(a))
		}
	}
	out := make([]SessionEntry, 0, len(byKey))
	for _, e := range byKey {
		if s, ok := known[e.ServerID]; ok {
			e.HostName, e.Known = s.name, true
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b SessionEntry) int {
		if c := b.Updated.Compare(a.Updated); c != 0 {
			return c
		}
		if c := strings.Compare(a.ServerID, b.ServerID); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// SessionList is every session of every host, for the page that shows it.
type SessionList struct {
	workspace string
	app       *AppState
	cx        *core.Scope
	// Entries are the sessions, the one that changed last first (tracked).
	Entries *core.Memo[[]SessionEntry]
	// reports are the answers by host, and failed the hosts whose last request got none.
	reports *core.Signal[map[string][]protocol.ControlSessionReport]
	failed  *core.Signal[map[string]bool]
	// asking counts the hosts that have not answered yet, again says that the list is wanted once more after them, and done hears that it is there.
	asking int
	again  bool
	done   []func()
	gone   bool
}

// NewSessionList lists the sessions while cx lives, and keeps asking the hosts for them while shown.
func NewSessionList(cx *core.Scope, app *AppState, shown func() bool) *SessionList {
	return NewWorkspaceSessionList(cx, app, "", shown)
}

// NewWorkspaceSessionList scopes both live sessions and archive reports to one workspace of the active computer. An empty workspace requests the fleet.
func NewWorkspaceSessionList(cx *core.Scope, app *AppState, workspace string, shown func() bool) *SessionList {
	l := &SessionList{workspace: workspace, app: app, cx: cx, reports: core.NewSignalFunc(cx, map[string][]protocol.ControlSessionReport{}, nil), failed: core.NewSignalFunc(cx, map[string]bool{}, maps.Equal[map[string]bool])}
	cx.Cleanup(func() { l.gone = true })
	l.Entries = core.NewMemoFunc(cx, func() []SessionEntry { return mergeSessions(l.sources()) }, slices.Equal[[]SessionEntry])
	// A host that comes back is asked at once, and so is everybody when a session leaves what the app follows: it was archived or deleted, which only the host can tell.
	fnvPair := func(a, b string) uint64 {
		const (
			offset64 = 14695981039346656037
			prime64  = 1099511628211
		)
		h := uint64(offset64)
		for i := 0; i < len(a); i++ {
			h ^= uint64(a[i])
			h *= prime64
		}
		h *= prime64 // NUL separator
		for i := 0; i < len(b); i++ {
			h ^= uint64(b[i])
			h *= prime64
		}
		h *= prime64 // NUL separator
		return h
	}
	on := core.NewMemo(cx, shown).Get
	followed := core.NewMemo(cx, func() uint64 {
		if !on() {
			return 0
		}
		var sum uint64
		for _, s := range l.sources() {
			if !s.offline && !s.unasked {
				sum += fnvPair("host", s.serverID)
			}
			for i := range s.sessions {
				if !s.sessions[i].Archived && (s.workspace == "" || s.sessions[i].WorkspaceID == s.workspace) {
					sum += fnvPair(s.serverID, s.sessions[i].ID)
				}
			}
		}
		return sum
	}).Get
	cx.Effect(func() {
		if !on() {
			return
		}
		followed()
		cx.Untrack(func() { l.Refresh(nil) })
	})
	var tick func()
	tick = func() {
		if core.Untracked(cx, on) {
			l.Refresh(nil)
		}
		cx.AfterFunc(sessionListPoll, tick)
	}
	cx.AfterFunc(sessionListPoll, tick)
	return l
}

// sources are the active host and the others the app reaches (tracked).
func (l *SessionList) sources() []sessionSource {
	s := l.app
	reports := l.reports.Get()
	id := s.ActiveHostID.Get()
	// While the host is dialed only its last answer says which daemon it is. A daemon's reports on its own sessions have no host ID.
	server := s.ServerInfo.Get().ServerID
	if i := slices.IndexFunc(reports[id], func(r protocol.ControlSessionReport) bool { return r.HostID == "" && r.ServerID != "" }); server == "" && i >= 0 {
		server = reports[id][i].ServerID
	}
	out := []sessionSource{{workspace: l.workspace, serverID: cmp.Or(server, id), name: s.ActiveHostName(), offline: s.Unreachable(), away: s.ActiveHostAway(), sessions: s.Sessions.Get(), reports: reports[id]}}
	if l.workspace != "" {
		return out
	}
	for _, h := range s.RemoteHosts() {
		out = append(out, sessionSource{serverID: cmp.Or(h.ServerID, h.ID), name: h.Name, offline: h.Status == RemoteOffline, away: h.Status == RemoteOffline, unasked: !s.asks(h), sessions: h.Sessions, reports: reports[h.ID]})
	}
	return out
}

// Missing names the hosts of which sessions can be missing (tracked): one that did not answer, or that is away and nothing is known of.
func (l *SessionList) Missing() []string {
	failed, listed := l.failed.Get(), map[string]bool{}
	for _, e := range l.Entries.Get() {
		listed[e.ServerID] = true
	}
	var out []string
	if failed[l.app.ActiveHostID.Get()] {
		out = append(out, l.app.ActiveHostName())
	}
	if l.workspace != "" {
		return out
	}
	for _, h := range l.app.RemoteHosts() {
		if failed[h.ID] || h.Status == RemoteOffline && !listed[cmp.Or(h.ServerID, h.ID)] {
			out = append(out, h.Name)
		}
	}
	return out
}

// Refresh asks the active host for the sessions of its fleet and every other host the app reaches for its own, and runs done, if set, once all have answered or failed to.
func (l *SessionList) Refresh(done func()) {
	if done != nil {
		l.done = append(l.done, done)
	}
	if l.asking > 0 {
		l.again = true
		return
	}
	s := l.app
	req := protocol.ControlSessionsRequest{Archived: true, Brief: true, Local: l.workspace != ""}
	ask := func(id string, call func(ctx context.Context, out *protocol.ControlSessionsResponse) error) {
		l.asking++
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), remoteSessionsTimeout)
			defer cancel()
			var res protocol.ControlSessionsResponse
			err := call(ctx, &res)
			s.Scope.Post(func() {
				if !l.gone {
					l.answered(id, res.Sessions, err)
				}
			})
		}()
	}
	if cl := s.HostClient(s.ActiveHostID.GetUntracked()); cl != nil && s.ConnStatus.GetUntracked() == "connected" {
		ask(s.ActiveHostID.GetUntracked(), func(ctx context.Context, out *protocol.ControlSessionsResponse) error {
			return cl.Call(ctx, protocol.MsgControlSessionsReq, req, out)
		})
	}
	if req.Local {
		if l.asking == 0 {
			l.finish()
		}
		return
	}
	fleet := map[string]bool{}
	for _, h := range s.HubHosts.GetUntracked() {
		fleet[h.ServerID] = h.ServerID != "" && s.ServerInfo.GetUntracked().Features.FleetEntry
	}
	hosts := core.Untracked(l.cx, s.RemoteHosts)
	// The computer that the active one is reached through answers for those that only it is linked to.
	entries := map[string]bool{}
	for _, h := range hosts {
		entries[h.Through] = h.Through != ""
	}
	for _, h := range hosts {
		if h.Through != "" || fleet[h.ServerID] && !entries[h.ID] {
			l.forget(h.ID)
		} else if core.Untracked(l.cx, func() bool { return s.asks(h) }) {
			ask(h.ID, func(ctx context.Context, out *protocol.ControlSessionsResponse) error {
				return s.callRemoteHost(ctx, h, protocol.MsgControlSessionsReq, req, out)
			})
		}
	}
	if l.asking == 0 {
		l.finish()
	}
}

// forget drops what host id answered itself, as another one now answers for it.
func (l *SessionList) forget(id string) {
	if l.failed.GetUntracked()[id] {
		failed := maps.Clone(l.failed.GetUntracked())
		delete(failed, id)
		l.failed.Set(failed)
	}
	if _, ok := l.reports.GetUntracked()[id]; ok {
		reports := maps.Clone(l.reports.GetUntracked())
		delete(reports, id)
		l.reports.Set(reports)
	}
}

func (l *SessionList) answered(id string, sessions []protocol.ControlSessionReport, err error) {
	l.cx.Batch(func() {
		failed := maps.Clone(l.failed.GetUntracked())
		delete(failed, id)
		if err != nil {
			// What it said before stays.
			failed[id] = true
		} else {
			reports := maps.Clone(l.reports.GetUntracked())
			reports[id] = sessions
			l.reports.Set(reports)
		}
		l.failed.Set(failed)
	})
	if l.asking--; l.asking > 0 {
		return
	}
	if l.again {
		l.again = false
		l.Refresh(nil)
		return
	}
	l.finish()
}

func (l *SessionList) finish() {
	done := l.done
	l.done = nil
	for _, f := range done {
		f()
	}
}

// Open shows the session of e as AppState.OpenSessionEntry does.
func (l *SessionList) Open(e SessionEntry) bool { return l.app.openSessionEntry(e, l.workspace) }

// OpenSessionEntry shows the session of e on its host, which becomes the active one. It reports false when the app does not reach the host. Right after the app went to another computer it does not know yet which ones that is linked to, and the session opens once it does.
func (s *AppState) OpenSessionEntry(e SessionEntry) bool { return s.openSessionEntry(e, "") }

// openSessionEntry is OpenSessionEntry from the history of workspace, "" for none.
func (s *AppState) openSessionEntry(e SessionEntry, workspace string) bool {
	if e.ServerID == cmp.Or(s.ServerInfo.GetUntracked().ServerID, s.ActiveHostID.GetUntracked()) {
		if s.OpenSession(e.ID) {
			return true
		}
		// A cold connection omits archived sessions, so a link waiting for the live directory would never open.
		if e.In(SessionsArchived) && !e.Offline {
			s.showArchived(workspace, e.ID)
			return true
		}
	}
	linksKnown := s.ConnStatus.GetUntracked() != "connected" || s.HubHosts.GetUntracked() != nil
	if e.Offline || !e.Known && linksKnown {
		return false
	}
	s.OpenSessionDeepLink(SessionDeepLink{ServerID: e.ServerID, SessionID: e.ID})
	return true
}
