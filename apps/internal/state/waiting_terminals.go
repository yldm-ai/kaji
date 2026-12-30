package state

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// terminalWaits reports whether the agent in terminal t waits for the user, as its hooks said.
func terminalWaits(t protocol.TerminalInfo) bool {
	return t.Active && t.Activity != nil && t.Activity.AttentionReason == protocol.TerminalAttentionNeedsInput
}

// noteWaitingTerminal takes what the daemon said of a terminal of any workspace into the terminals that wait for the user.
func (s *AppState) noteWaitingTerminal(t protocol.TerminalInfo) {
	if s.waitingTerminalReads.changed != nil {
		s.waitingTerminalReads.changed[t.ID] = true
	}
	was := s.waitingTerminals.GetUntracked()
	at := slices.IndexFunc(was, func(w protocol.TerminalInfo) bool { return w.ID == t.ID })
	if at < 0 && !terminalWaits(t) {
		return
	}
	next := slices.Clone(was)
	if at >= 0 {
		next = slices.Delete(next, at, at+1)
	}
	if terminalWaits(t) {
		next = append(next, t)
	}
	s.setWaitingTerminals(next)
}

// setWaitingTerminals shows the ones that wait the longest first, as the workspaces beside them.
func (s *AppState) setWaitingTerminals(list []protocol.TerminalInfo) {
	slices.SortStableFunc(list, func(a, b protocol.TerminalInfo) int {
		return cmp.Or(cmp.Compare(a.Activity.ChangedAt, b.Activity.ChangedAt), cmp.Compare(a.ID, b.ID))
	})
	s.waitingTerminals.Set(list)
}

// waitingTerminalReads tells the reads of the terminals that wait apart: only the latest counts, and what the daemon said of a terminal while it ran is newer than its answer (UI goroutine).
type waitingTerminalReads struct {
	latest  uint64
	changed map[string]bool
}

// loadWaitingTerminals reads which terminals wait on a daemon the app just connected to.
func (s *AppState) loadWaitingTerminals(cl *client.Client) {
	r := &s.waitingTerminalReads
	r.latest++
	r.changed = map[string]bool{}
	read := r.latest
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, err := cl.ListTerminals(ctx, "")
		s.Scope.Post(func() {
			if r.latest != read {
				return
			}
			changed := r.changed
			r.changed = nil
			if err != nil {
				return
			}
			s.setWaitingTerminals(mergeWaitingTerminals(s.waitingTerminals.GetUntracked(), list, changed))
		})
	}()
}

// mergeWaitingTerminals are the terminals of list that wait, with those that changed since it was read as they stand in cur.
func mergeWaitingTerminals(cur, list []protocol.TerminalInfo, changed map[string]bool) []protocol.TerminalInfo {
	var out []protocol.TerminalInfo
	for _, t := range list {
		if terminalWaits(t) && !changed[t.ID] {
			out = append(out, t)
		}
	}
	for _, t := range cur {
		if changed[t.ID] {
			out = append(out, t)
		}
	}
	return out
}

// forgetWaitingTerminals clears them as the app leaves a host, whose answer may still be under way.
func (s *AppState) forgetWaitingTerminals() {
	s.waitingTerminalReads.latest++
	s.waitingTerminalReads.changed = nil
	s.waitingTerminals.Set(nil)
}

// WaitingTerminal is a terminal whose agent waits for the user, and the workspace it belongs to.
type WaitingTerminal struct {
	Terminal  protocol.TerminalInfo
	Workspace protocol.Workspace
}

// EqualWaitingTerminal reports whether a and b read the same in a list.
func EqualWaitingTerminal(a, b WaitingTerminal) bool {
	return a.Terminal.ID == b.Terminal.ID && a.Terminal.Title == b.Terminal.Title && a.Workspace.ID == b.Workspace.ID && a.Workspace.Title == b.Workspace.Title
}

// WaitingTerminals are the terminals of the active host whose agents wait for the user (tracked), the longest wait first. A phone has none, as it shows no terminals.
func (h *HomeState) WaitingTerminals() []WaitingTerminal {
	list := h.app.waitingTerminals.Get()
	if len(list) == 0 || h.app.SinglePane.Get() {
		return nil
	}
	workspaces := h.app.Workspaces.Get()
	if len(workspaces) == 0 {
		return nil
	}
	out := make([]WaitingTerminal, 0, len(list))
	if len(list) == 1 || len(workspaces) <= 16 {
		for ti := range list {
			t := &list[ti]
			for wi := range workspaces {
				if workspaces[wi].ID == t.WorkspaceID {
					if !workspaces[wi].Archived {
						out = append(out, WaitingTerminal{Terminal: *t, Workspace: workspaces[wi]})
					}
					break
				}
			}
		}
		return out
	}
	// Index only the referenced workspace IDs so we scan workspaces once with a small map.
	need := make(map[string]int, len(list))
	for i := range list {
		need[list[i].WorkspaceID] = -1
	}
	remaining := len(need)
	for i := range workspaces {
		if idx, want := need[workspaces[i].ID]; want && idx < 0 {
			need[workspaces[i].ID] = i
			remaining--
			if remaining == 0 {
				break
			}
		}
	}
	for i := range list {
		if wi, ok := need[list[i].WorkspaceID]; ok && wi >= 0 && !workspaces[wi].Archived {
			out = append(out, WaitingTerminal{Terminal: list[i], Workspace: workspaces[wi]})
		}
	}
	return out
}

// ListedTerminals are the WaitingTerminals Home's list shows beside its Needs you rows (tracked): none while the list is narrowed to another host.
func (h *HomeState) ListedTerminals() []WaitingTerminal {
	if id := h.HostScope(); id != "" && id != h.app.ActiveHostID.Get() {
		return nil
	}
	return h.WaitingTerminals()
}
