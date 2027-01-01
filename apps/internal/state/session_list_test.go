package state

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSessionCategoriesAddUp(t *testing.T) {
	want := map[string]SessionCategory{
		protocol.HookStateRunning: SessionsRunning, protocol.HookStateWaiting: SessionsRunning, protocol.HookStateWaitingReset: SessionsRunning, "from a newer daemon": SessionsRunning,
		protocol.HookStateNeedsInput: SessionsNeedsInput, protocol.HookStateBlocked: SessionsBlocked,
		protocol.HookStateDone: SessionsDone, protocol.HookStateClosed: SessionsDone, protocol.HookStateWaitingInput: SessionsDone,
		protocol.HookStateFailed: SessionsFailed, protocol.HookStateArchived: SessionsArchived,
	}
	var list []SessionEntry
	for s, c := range want {
		e := SessionEntry{ID: s, State: s}
		list = append(list, e)
		for _, chip := range SessionCategories {
			if got := e.In(chip); got != (chip == c || chip == SessionsAll || chip == SessionsActive && (c == SessionsRunning || c == SessionsNeedsInput || c == SessionsBlocked)) {
				t.Errorf("%s under %s = %v", s, chip, got)
			}
		}
	}
	counts, sum := CountSessions(list), 0
	for _, c := range SessionGroups {
		sum += counts[c]
	}
	if counts[SessionsAll] != len(want) || sum != len(want) || counts[SessionsRunning] != 4 || counts[SessionsActive] != 6 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestMergeSessionsInOneWorkspace(t *testing.T) {
	got := mergeSessions([]sessionSource{{serverID: "home", workspace: "docs", reports: []protocol.ControlSessionReport{
		{ServerID: "home", SessionID: "archived", WorkspaceID: "docs", State: protocol.HookStateArchived},
		{ServerID: "other", SessionID: "foreign", WorkspaceID: "docs"},
		{HostID: "linked", SessionID: "linked", WorkspaceID: "docs"},
		{ServerID: "home", SessionID: "unrelated", WorkspaceID: "code"},
		{ServerID: "home", SessionID: "unknown"},
	}}})
	if len(got) != 1 || got[0].ID != "archived" || !got[0].In(SessionsArchived) {
		t.Fatalf("workspace reports: %+v", got)
	}
}

func TestMergeSessions(t *testing.T) {
	report := func(server, host, id, state string, minutes int, offline bool) protocol.ControlSessionReport {
		return protocol.ControlSessionReport{ServerID: server, HostName: host, SessionID: id, State: state, HostOffline: offline, UpdatedAt: new(minutesAgo(minutes))}
	}
	got := mergeSessions([]sessionSource{
		{serverID: "entry", name: "Laptop", sessions: []protocol.SessionSnapshot{controlSession("se-1", "w", 1, working, func(a *protocol.SessionSnapshot) { a.LastSequence = 1 })},
			reports: []protocol.ControlSessionReport{report("entry", "laptop.local", "se-1", protocol.HookStateDone, 5, false), report("entry", "laptop.local", "se-old", protocol.HookStateArchived, 90, false)}},
		// The center has lost a host that it still knows a session of, and says something newer of its own than the app has polled.
		{serverID: "center", name: "Studio", sessions: []protocol.SessionSnapshot{controlSession("se-2", "w", 9, working)},
			reports: []protocol.ControlSessionReport{report("center", "center", "se-2", protocol.HookStateFailed, 2, false), report("far", "Build Server", "se-1", protocol.HookStateRunning, 30, true), report("away", "gone", "se-3", protocol.HookStateDone, 3, false)}},
		{serverID: "away", name: "Old Laptop", offline: true, sessions: []protocol.SessionSnapshot{controlSession("se-3", "w", 1, working), controlSession("se-4", "w", 40, working)}},
	})
	type row struct {
		key, host, state string
		offline, known   bool
	}
	var rows []row
	for _, e := range got {
		rows = append(rows, row{e.Key(), e.HostName, e.State, e.Offline, e.Known})
	}
	want := []row{
		{"entry/se-1", "Laptop", protocol.HookStateRunning, false, true},
		{"center/se-2", "Studio", protocol.HookStateFailed, false, true},
		// The app cannot reach it, the center can.
		{"away/se-3", "Old Laptop", protocol.HookStateDone, false, true},
		{"far/se-1", "Build Server", protocol.HookStateRunning, true, false},
		{"away/se-4", "Old Laptop", protocol.HookStateRunning, true, true},
		{"entry/se-old", "Laptop", protocol.HookStateArchived, false, true},
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("rows:\n%+v\nwant:\n%+v", rows, want)
	}
	if !got[0].Updated.Equal(controlNow.Add(-time.Minute)) {
		t.Fatalf("updated at %v", got[0].Updated)
	}
}

func TestMergeSessionsKeepsOneIDOfTwoHosts(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	// mergeSessions composite key and deterministic order.
	merged := mergeSessions([]sessionSource{
		{serverID: "srv-a", name: "Alpha", sessions: []protocol.SessionSnapshot{
			{ID: "s1", Title: "One", UpdatedAt: now},
			{ID: "s2", Title: "Two", UpdatedAt: now.Add(time.Minute)},
		}},
		{serverID: "srv-b", name: "Beta", sessions: []protocol.SessionSnapshot{
			{ID: "s1", Title: "SameID", UpdatedAt: now},
		}},
	})
	if len(merged) != 3 || merged[0].ID != "s2" || merged[1].ServerID != "srv-a" || merged[2].ServerID != "srv-b" {
		t.Fatalf("mergeSessions = %+v", merged)
	}
}
