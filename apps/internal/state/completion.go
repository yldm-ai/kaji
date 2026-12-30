package state

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func canCompleteFromIndices(sessions []protocol.SessionSnapshot, indices []int) bool {
	if len(indices) == 0 {
		return false
	}
	hasLive := false
	for _, idx := range indices {
		a := &sessions[idx]
		if a.Archived {
			continue
		}
		if sessionWorkingPtr(a) || a.ActiveTurnID != "" || len(a.PendingPermissions)+len(a.PendingQuestions)+len(a.QueuedMessages) > 0 || a.UsageLimit.WaitingForReset() {
			return false
		}
		hasLive = true
	}
	return hasLive
}

func completionStampFromIndices(sessions []protocol.SessionSnapshot, indices []int) (string, bool) {
	if len(indices) == 0 {
		return "", false
	}
	tree := make(map[string]protocol.DonePosition, len(indices))
	for _, idx := range indices {
		a := &sessions[idx]
		if a.Archived {
			continue
		}
		if sessionWorkingPtr(a) || a.ActiveTurnID != "" || len(a.PendingPermissions)+len(a.PendingQuestions)+len(a.QueuedMessages) > 0 || a.UsageLimit.WaitingForReset() {
			return "", false
		}
		tree[a.ID] = protocol.DonePosition{Epoch: a.Epoch, Sequence: a.LastSequence, Status: a.Status, Failure: a.LastError}
	}
	if len(tree) == 0 {
		return "", false
	}
	return protocol.DoneStamp(tree), true
}

// A completion belongs to the settled session tree. Reading, pinning and renaming do not change its timeline.
func completionStamp(id string, sessions []protocol.SessionSnapshot) (string, bool) {
	var direct []int
	hasParents := false
	for i := range sessions {
		if sessions[i].WorkspaceID == id {
			direct = append(direct, i)
		}
		if sessions[i].ParentSessionID != "" {
			hasParents = true
		}
	}
	indices := direct
	if hasParents && len(direct) > 0 {
		children := make(map[string][]int)
		for i := range sessions {
			if p := sessions[i].ParentSessionID; p != "" {
				children[p] = append(children[p], i)
			}
		}
		hasKids := false
		for _, idx := range direct {
			if len(children[sessions[idx].ID]) > 0 {
				hasKids = true
				break
			}
		}
		if hasKids {
			seen := make(map[int]struct{}, len(direct)*2)
			queue := make([]int, 0, len(direct)*2)
			for _, idx := range direct {
				seen[idx] = struct{}{}
				queue = append(queue, idx)
			}
			for head := 0; head < len(queue); head++ {
				for _, childIdx := range children[sessions[queue[head]].ID] {
					if _, ok := seen[childIdx]; !ok {
						seen[childIdx] = struct{}{}
						queue = append(queue, childIdx)
					}
				}
			}
			indices = queue
		}
	}
	return completionStampFromIndices(sessions, indices)
}

// doneMark is a mark on a workspace, one the host keeps or one of this device.
type doneMark struct{ workspace, stamp string }

func (sh *ShellUIState) computeCompletedSet() map[string]bool {
	marks := sh.completions.Get()
	host := hostDraftKey(sh.app.ActiveHostID.Get(), "")
	var candidates []doneMark
	for key, mark := range marks {
		if mark == "" {
			continue
		}
		if id, ok := strings.CutPrefix(key, host); ok {
			candidates = append(candidates, doneMark{id, mark})
		}
	}
	workspaces := sh.app.Workspaces.Get()
	for i := range workspaces {
		if w := &workspaces[i]; w.DoneMark != "" {
			candidates = append(candidates, doneMark{w.ID, w.DoneMark})
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	sessions := sh.app.Sessions.Get()
	if len(sessions) == 0 {
		return nil
	}
	var ix *sessionTreeIndex
	if sh.app.sessionTree != nil {
		ix = sh.app.sessionTree.Get()
	} else {
		ix = buildSessionTreeIndex(sessions)
	}
	out := make(map[string]bool, len(candidates))
	var scratch []int
	for _, c := range candidates {
		scratch = ix.scopeIndices(c.workspace, scratch)
		if stamp, ok := completionStampFromIndices(sessions, scratch); ok && stamp == c.stamp {
			out[c.workspace] = true
		}
	}
	return out
}

// CompletedSet returns the read-only set of completed workspace IDs on the active host (tracked).
func (sh *ShellUIState) CompletedSet() map[string]bool {
	return sh.completedWorkspaces()
}

func (sh *ShellUIState) IsCompleted(id string) bool {
	if sh.completedSet != nil {
		return sh.completedSet.Get()[id]
	}
	mark := sh.completions.Get()[hostDraftKey(sh.app.ActiveHostID.Get(), id)]
	kept := ""
	workspaces := sh.app.Workspaces.Get()
	if i := slices.IndexFunc(workspaces, func(w protocol.Workspace) bool { return w.ID == id }); i >= 0 {
		kept = workspaces[i].DoneMark
	}
	if mark == "" && kept == "" {
		return false
	}
	stamp, ok := completionStamp(id, sh.app.Sessions.Get())
	return ok && (stamp == mark || stamp == kept)
}

// CanComplete reports whether the user can mark the workspace as done: its sessions are settled, and this device may change it (tracked).
func (sh *ShellUIState) CanComplete(id string) bool {
	if !sh.canMarkDone() || sh.IsCompleted(id) {
		return false
	}
	if sh.app.sessionTree != nil {
		ix := sh.app.sessionTree.Get()
		var buf [16]int
		indices := ix.scopeIndices(id, buf[:0])
		return canCompleteFromIndices(ix.sessions, indices)
	}
	_, ok := completionStamp(id, sh.app.Sessions.Get())
	return ok
}

// canMarkDone reports whether this device may set and take away done marks on the host (tracked).
func (sh *ShellUIState) canMarkDone() bool {
	return sh.app.ServerInfo.Get().Access.Allows(protocol.PermWorkspaceWrite)
}

// CanToggleDone reports whether the user can mark the workspace as done or take its mark away (tracked).
func (sh *ShellUIState) CanToggleDone(id string) bool {
	return sh.canMarkDone() && sh.IsCompleted(id) || sh.CanComplete(id)
}

// ReopenTask takes the done mark of the workspace away.
func (sh *ShellUIState) ReopenTask(id string) {
	sh.dropLocalMarks(sh.app.ActiveHostID.GetUntracked(), map[string]string{id: ""})
	sh.writeDoneMarks(map[string]string{id: ""}, true)
}

// dropLocalMarks forgets the marks that this device keeps for workspaces of host, each only while it has the stamp given, or whatever it has for "".
func (sh *ShellUIState) dropLocalMarks(host string, stamps map[string]string) {
	book := maps.Clone(sh.completions.GetUntracked())
	n := len(book)
	for id, stamp := range stamps {
		if key := hostDraftKey(host, id); stamp == "" || book[key] == stamp {
			delete(book, key)
		}
	}
	if len(book) == n {
		return
	}
	if err := sh.completions.Set(book); err != nil {
		sh.app.NotifyError(err.Error())
	}
}

// doneWrite is a done mark on its way to the host that keeps it, or its removal when stamp is empty.
type doneWrite struct {
	cl              *client.Client
	host, id, stamp string
	asked           bool // the user waits for it, so a failure is told
}

// writeDoneMarks sends stamps, by workspace, to the host, which keeps the done marks. One is on its way at a time, so that Undo arrives after what it takes back. A mark that does not reach the host stays on this device and goes out with the next connection.
func (sh *ShellUIState) writeDoneMarks(stamps map[string]string, asked bool) {
	s := sh.app
	cl := s.Client()
	if cl == nil {
		return
	}
	idle := len(sh.doneWrites) == 0
	for _, id := range slices.Sorted(maps.Keys(stamps)) {
		sh.doneWrites = append(sh.doneWrites, doneWrite{cl, s.ActiveHostID.GetUntracked(), id, stamps[id], asked})
	}
	if idle {
		sh.nextDoneWrite()
	}
}

// nextDoneWrite sends the first of doneWrites, and the others after it. Those for a connection that is over are left out.
func (sh *ShellUIState) nextDoneWrite() {
	s := sh.app
	sh.doneWrites = slices.DeleteFunc(sh.doneWrites, func(w doneWrite) bool { return w.cl != s.Client() })
	if len(sh.doneWrites) == 0 {
		return
	}
	w := sh.doneWrites[0]
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := w.cl.SetWorkspaceDone(ctx, protocol.WorkspaceDoneRequest{WorkspaceID: w.id, Stamp: w.stamp})
		s.Scope.Post(func() {
			s.Scope.Batch(func() { sh.doneWritten(w, saved, err) })
			sh.doneWrites = sh.doneWrites[1:]
			sh.nextDoneWrite()
		})
	}()
}

// doneWritten takes the answer to w. The host has the mark now or does not take it, so this device forgets its own, unless nothing arrived or the host runs an older Kaji that keeps no marks: there they stay with this device until the host is updated.
func (sh *ShellUIState) doneWritten(w doneWrite, saved protocol.Workspace, err error) {
	s := sh.app
	here := s.Client() == w.cl
	if err == nil && here {
		s.upsertWorkspace(saved)
	}
	older := protocol.IsUnsupportedRPCError(err)
	lost := older || outboxRetryable(err)
	if err != nil && !older && w.asked && here && (w.stamp == "" || !lost) {
		s.NotifyError(err.Error())
	}
	if w.stamp != "" && !lost {
		sh.dropLocalMarks(w.host, map[string]string{w.id: w.stamp})
	}
}

// carryDoneMarks gives the host the done marks that this device kept for it: all of them once, since apps used to keep the marks, and later those set while the host was away. A mark on a workspace that is gone or went on since, or that the host has already, is forgotten. It runs once for a connection, when the lists of the host are there.
func (sh *ShellUIState) carryDoneMarks() {
	s := sh.app
	if !core.Untracked(s.Scope, sh.canMarkDone) {
		return
	}
	host := s.ActiveHostID.GetUntracked()
	sessions := s.Sessions.GetUntracked()
	carry, drop := map[string]string{}, map[string]string{}
	for key, mark := range sh.completions.GetUntracked() {
		id, ok := strings.CutPrefix(key, hostDraftKey(host, ""))
		if !ok {
			continue
		}
		ws := s.workspaceByID(id)
		stamp, settled := completionStamp(id, sessions)
		switch {
		case ws == nil || ws.Archived || settled && (stamp != mark || stamp == ws.DoneMark):
			drop[id] = mark
		case settled:
			carry[id] = mark
		}
	}
	sh.dropLocalMarks(host, drop)
	sh.writeDoneMarks(carry, false)
}

// DoneWorkspaces records the same non-destructive action for manual and scheduled tasks. Never close editors or remove a checkout here. The rows show it at once, and the host keeps it from then on.
func (sh *ShellUIState) DoneWorkspaces(ids []string) {
	app := sh.app
	if !core.Untracked(app.Scope, sh.canMarkDone) {
		return
	}
	host := app.ActiveHostID.GetUntracked()
	marks := maps.Clone(sh.completions.GetUntracked())
	if marks == nil {
		marks = map[string]string{}
	}
	completed := map[string]string{}
	unread := map[string]bool{}
	sessions := app.Sessions.GetUntracked()
	for _, w := range app.Workspaces.GetUntracked() {
		if w.Archived || !slices.Contains(ids, w.ID) {
			continue
		}
		stamp, ok := completionStamp(w.ID, sessions)
		key := hostDraftKey(host, w.ID)
		if !ok || marks[key] == stamp || w.DoneMark == stamp {
			continue
		}
		completed[w.ID] = stamp
		marks[key] = stamp
		for _, a := range sessions {
			if a.WorkspaceID == w.ID && !a.Archived && a.AttentionRequired {
				unread[w.ID] = true
			}
		}
	}
	if len(completed) == 0 {
		return
	}
	cur := app.SelectedWorkspaceID.GetUntracked()
	order := sh.untrackedNeedsOrder()
	order = slices.DeleteFunc(slices.Clone(order), func(id string) bool { return id != cur && completed[id] != "" })
	if err := sh.completions.Set(marks); err != nil {
		app.NotifyError(err.Error())
		return
	}
	sh.writeDoneMarks(completed, true)
	sh.ClearSelection()
	if completed[cur] != "" && app.ActiveNav.GetUntracked() == NavWorkspace {
		if next := nextNeeding(order, cur); next != "" {
			app.SelectWorkspace(next)
		}
	}
	for id := range unread {
		app.MarkWorkspaceRead(id)
	}
	seq := sh.offerUndo(func() {
		if host == app.ActiveHostID.GetUntracked() {
			takeBack := map[string]string{}
			for id, stamp := range completed {
				if unread[id] && sh.IsCompleted(id) {
					app.MarkWorkspaceUnread(id)
				}
				// Another mark there is the word of another device.
				if ws := app.workspaceByID(id); ws != nil && (ws.DoneMark == "" || ws.DoneMark == stamp) {
					takeBack[id] = ""
				}
			}
			sh.writeDoneMarks(takeBack, true)
		}
		sh.dropLocalMarks(host, completed)
	})
	app.Toasts.Show(ui.ToastContent{Title: fmt.Sprintf("%s · %d", locales.InboxDone(app.Scope), len(completed)), Action: locales.ShellUndo(app.Scope), OnAction: func() { sh.runUndo(seq) }, Duration: undoWindow, OnClose: func() { sh.closeUndo(seq) }})
}
