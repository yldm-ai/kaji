package state

import (
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// writeLog orders what the app learns about one kind of entity. A push, the answer to a change and a list come over ways of their own, and the daemon sends a record only after it let go of its lock, so an older one can arrive after a newer one. count is read from any goroutine, the rest is used on the scope's goroutine only.
type writeLog struct {
	// count numbers the local writes (upsertWorkspace, upsertSession), so a list can tell which entries changed after it was read.
	count atomic.Uint64
	last  map[string]uint64 // entity ID -> count at its latest write
	// known are the entities learned over the present connection. Only between two records of one connection does the higher Sequence, the daemon's number of the save, tell the newer: a daemon that got a backup back counts from an earlier number on.
	known map[string]bool
	// gone are the entities deleted over the present connection. A change the daemon was about to send can still follow the deletion.
	gone map[string]bool
	// landed is the number of the newest refresh whose list was taken.
	landed uint64
}

// mark records a write of the entity id.
func (l *writeLog) mark(id string) {
	n := l.count.Add(1)
	if l.last == nil {
		l.last = map[string]uint64{}
	}
	l.last[id] = n
	l.know(id)
}

func (l *writeLog) know(id string) {
	if l.known == nil {
		l.known = map[string]bool{}
	}
	l.known[id] = true
}

// remove records that the entity id was deleted.
func (l *writeLog) remove(id string) {
	l.mark(id)
	if l.gone == nil {
		l.gone = map[string]bool{}
	}
	l.gone[id] = true
}

// late reports whether a record of the entity id with Sequence got is older than the one the app has with Sequence have.
func (l *writeLog) late(id string, have, got int64) bool { return l.known[id] && have > got }

// land reports whether the list that refresh number refresh read is to be taken: not once the list of a later refresh was.
func (l *writeLog) land(refresh uint64) bool {
	if refresh < l.landed {
		return false
	}
	l.landed = refresh
	return true
}

// mergeListed returns fetched, a list read after write number since of l, with what was written since then as current has it, unless the list has a later save: a changed entry in its place, a new one before the others or, with atEnd, after them, and a removed one left out. key is the ID and the Sequence of an entry, 0 for a kind that has none.
func mergeListed[T any](fetched, current []T, l *writeLog, since uint64, key func(T) (string, int64), atEnd bool) []T {
	written := map[string]T{}
	for _, v := range current {
		if id, _ := key(v); l.last[id] > since {
			written[id] = v
		}
	}
	out := make([]T, 0, len(fetched)+len(written))
	for _, v := range fetched {
		id, seq := key(v)
		cur, ok := written[id]
		if !ok && l.last[id] > since {
			continue
		}
		delete(written, id)
		if ok {
			if _, have := key(cur); have >= seq {
				v = cur
			}
		}
		l.know(id)
		out = append(out, v)
	}
	var created []T
	for _, v := range current {
		id, _ := key(v)
		if _, ok := written[id]; ok {
			created = append(created, v)
		}
	}
	if atEnd {
		return append(out, created...)
	}
	return append(created, out...)
}

// refreshPoint is where the lists stood when a refresh began to read them.
type refreshPoint struct {
	number                                            uint64
	workspaces, sessions, projects, labels, schedules uint64
}

// beginRefresh numbers a refresh.
func (s *AppState) beginRefresh() refreshPoint {
	s.refreshes++
	return refreshPoint{number: s.refreshes, workspaces: s.workspaceWrites.count.Load(), sessions: s.sessionWrites.count.Load(), projects: s.projectWrites.count.Load(), labels: s.labelWrites.count.Load(), schedules: s.scheduleWrites.count.Load()}
}

// newConnection forgets the order of what earlier connections told.
func (s *AppState) newConnection() {
	for _, l := range []*writeLog{&s.workspaceWrites, &s.sessionWrites, &s.projectWrites, &s.labelWrites, &s.scheduleWrites} {
		l.known, l.gone = nil, nil
	}
}

// mergeWorkspaceSnapshot returns fetched, a workspace list read after write number since, with the workspaces written locally since then kept as they are now. The list read can predate them: RefreshAll's snapshot taken at connect lands after the demo or a new workspace was created and selected, and replacing the list with it would drop the selected workspace and unmount the open workspace, with its panes' state, until the next refresh. A checkout status pushed since the list was read is no such write. Of either record the status read last is kept.
func (s *AppState) mergeWorkspaceSnapshot(fetched []protocol.Workspace, since uint64) []protocol.Workspace {
	current := s.Workspaces.GetUntracked()
	known := make(map[string]protocol.Workspace, len(current))
	newer := map[string]protocol.Workspace{}
	for _, w := range current {
		known[w.ID] = w
		if s.workspaceWrites.last[w.ID] > since {
			newer[w.ID] = w
		}
	}
	out := make([]protocol.Workspace, 0, len(fetched)+len(newer))
	for _, w := range fetched {
		s.workspaceWrites.know(w.ID)
		cur, ok := newer[w.ID]
		delete(newer, w.ID)
		if ok && cur.Sequence >= w.Sequence {
			w = withNewestStatus(cur, w)
		} else {
			w = withNewestStatus(w, known[w.ID])
		}
		out = append(out, w)
	}
	// Workspaces the list does not have yet go first, where upsertWorkspace puts a new one.
	var created []protocol.Workspace
	for _, w := range current {
		if _, ok := newer[w.ID]; ok {
			created = append(created, w)
		}
	}
	return append(created, out...)
}

// withNewestStatus returns w with the checkout status of other, another record of the same workspace, when that was read later. The daemon stores a status only now and then, so the record it sends after a rename or a label can carry one from the creation of the workspace.
func withNewestStatus(w, other protocol.Workspace) protocol.Workspace {
	if other.CheckoutStatus == nil || other.Cwd != w.Cwd || w.CheckoutStatus != nil && !other.CheckoutStatus.UpdatedAt.After(w.CheckoutStatus.UpdatedAt) {
		return w
	}
	st := *other.CheckoutStatus
	if w.BaseBranch != "" {
		st.BaseBranch = w.BaseBranch
	}
	w.CheckoutStatus = &st
	return w
}

// sessionOutdated reports whether fetched, a session of a list read after session write number since, is older than cur, the one the app has. Sequence numbers the saves of the daemon. What it sends without a save, such as what a session is doing, leaves the number as it is, so between equals the one written since the read counts.
func (s *AppState) sessionOutdated(fetched, cur protocol.SessionSnapshot, since uint64) bool {
	if cur.Sequence != fetched.Sequence {
		return s.sessionWrites.late(cur.ID, cur.Sequence, fetched.Sequence)
	}
	return s.sessionWrites.last[cur.ID] > since || fetched.Status == protocol.SessionStatusRunning &&
		(len(cur.PendingPermissions) > len(fetched.PendingPermissions) || len(cur.PendingQuestions) > len(fetched.PendingQuestions))
}

// mergeSessionSnapshot returns fetched, a session list read after session write number since, with every session the app has a newer record of as it is now. RefreshAll reads the sessions before its other requests, so one created or pushed while those run is not in the list it applies yet, and one deleted meanwhile still is.
func (s *AppState) mergeSessionSnapshot(fetched []protocol.SessionSnapshot, since uint64) []protocol.SessionSnapshot {
	current := s.Sessions.GetUntracked()
	existing := make(map[string]int, len(current))
	for i := range current {
		existing[current[i].ID] = i
	}
	listed := make(map[string]bool, len(fetched))
	out := make([]protocol.SessionSnapshot, 0, len(fetched))
	for _, a := range fetched {
		listed[a.ID] = true
		i, have := existing[a.ID]
		if !have && s.sessionWrites.last[a.ID] > since {
			continue
		}
		a = s.stripResolvedPermissions(a)
		if have {
			if cur := s.stripResolvedPermissions(current[i]); s.sessionOutdated(a, cur, since) {
				a = cur
			}
		}
		s.sessionWrites.know(a.ID)
		out = append(out, a)
	}
	var created []protocol.SessionSnapshot
	for _, a := range current {
		// An archived session is in no list, so the one being read stays here for as long as it is on screen.
		if !listed[a.ID] && (s.sessionWrites.last[a.ID] > since || a.Archived && a.ID == s.SelectedSessionID.GetUntracked()) {
			created = append(created, a)
		}
	}
	return append(created, out...)
}
