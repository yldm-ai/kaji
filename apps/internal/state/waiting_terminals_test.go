//go:build !js

package state

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWaitingTerminals(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	term := func(id, ws, reason string, at int64) protocol.TerminalInfo {
		return protocol.TerminalInfo{ID: id, WorkspaceID: ws, Active: true, Activity: &protocol.TerminalActivity{State: protocol.TerminalActivityIdle, AttentionReason: reason, ChangedAt: at}}
	}
	const waits = protocol.TerminalAttentionNeedsInput
	want := func(what string, ids ...string) {
		t.Helper()
		app.Settle()
		var got []string
		for _, w := range s.Home.ListedTerminals() {
			got = append(got, w.Terminal.ID)
		}
		if !slices.Equal(got, ids) {
			t.Errorf("%s: %v wait, want %v", what, got, ids)
		}
	}
	app.Post(func() {
		s.Workspaces.Set([]protocol.Workspace{{ID: "a"}, {ID: "b"}, {ID: "gone", Archived: true}})
		s.noteWaitingTerminal(term("late", "a", waits, 20))
		s.noteWaitingTerminal(term("early", "b", waits, 10))
		s.noteWaitingTerminal(term("done", "a", protocol.TerminalAttentionFinished, 5))
		s.noteWaitingTerminal(term("archived", "gone", waits, 1))
		s.noteWaitingTerminal(term("nowhere", "", waits, 1))
	})
	want("the longest wait first", "early", "late")
	if n := s.Home.WaitingCount(); n != 2 {
		t.Errorf("the badge counts %d, want 2", n)
	}
	app.Post(func() { _ = s.Home.HostFilter.Set(s.ActiveHostID.GetUntracked()) })
	want("Home shows the active host alone", "early", "late")
	app.Post(func() {
		s.noteWaitingTerminal(term("early", "b", "", 30))
		ended := term("late", "a", waits, 20)
		ended.Active = false
		s.noteWaitingTerminal(ended)
	})
	want("one was answered, one ended")
	app.Post(func() {
		s.noteWaitingTerminal(term("late", "a", waits, 40))
		s.SinglePane.Set(true)
	})
	want("a phone shows no terminals")
	app.Post(func() {
		s.SinglePane.Set(false)
		s.forgetWaitingTerminals()
	})
	want("the app left the host")
}

// The answer to a read says how a terminal was, the events since how it is.
func TestMergeWaitingTerminals(t *testing.T) {
	waiting := func(id string) protocol.TerminalInfo {
		return protocol.TerminalInfo{ID: id, Active: true, Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}}
	}
	got := mergeWaitingTerminals(
		[]protocol.TerminalInfo{waiting("asked-since"), waiting("before-the-reconnect")},
		[]protocol.TerminalInfo{waiting("answered-since"), waiting("still"), {ID: "quiet", Active: true}},
		map[string]bool{"asked-since": true, "answered-since": true},
	)
	var ids []string
	for _, t := range got {
		ids = append(ids, t.ID)
	}
	if want := []string{"still", "asked-since"}; !slices.Equal(ids, want) {
		t.Errorf("merged %v, want %v", ids, want)
	}
}

func TestWaitingTerminalsLeaveOutArchivedWorkspaces(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	workspaces := make([]protocol.Workspace, 30)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%02d", i), Title: fmt.Sprintf("WS %02d", i), Archived: i == 25}
	}
	terms := []protocol.TerminalInfo{
		{ID: "t1", WorkspaceID: "ws-28", Active: true, Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}},
		{ID: "t2", WorkspaceID: "ws-25", Active: true, Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}}, // archived -> skipped
		{ID: "t3", WorkspaceID: "ws-03", Active: true, Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}},
	}
	app.Workspaces.Set(workspaces)
	app.waitingTerminals.Set(terms)
	got := app.Home.WaitingTerminals()
	if len(got) != 2 || got[0].Terminal.ID != "t1" || got[1].Terminal.ID != "t3" {
		t.Fatalf("WaitingTerminals = %+v", got)
	}
}
