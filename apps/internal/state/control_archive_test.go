package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func archivedTask(server, session string, minutes int, change ...func(*protocol.TaskRecord)) protocol.TaskRecord {
	r := protocol.TaskRecord{ID: "tk-" + session, ServerID: server, HostName: "Host " + server, SessionID: session, WorkspaceID: "w-" + session, Title: "Task " + session, Provider: "claude", Status: protocol.TaskArchived, UpdatedAt: minutesAgo(minutes)}
	for _, c := range change {
		c(&r)
	}
	return r
}

func TestControlArchive(t *testing.T) {
	workspaces := []protocol.Workspace{{ID: "w-a", ProjectID: "kaji", Archived: true}, {ID: "live", ProjectID: "kaji"}, {ID: "old", ProjectID: "kaji", Title: "Old", Archived: true}}
	put := func(a *protocol.SessionSnapshot) { a.Archived = true }
	sessions := []protocol.SessionSnapshot{
		controlSession("back", "live", 1),
		controlSession("just", "live", 2, put),
		controlSession("a", "w-a", 5, put),
		controlSession("in-old", "old", 9),
		controlSession("side", "live", 2, put, func(a *protocol.SessionSnapshot) { a.SideChatOf = "back" }),
	}
	remote := []RemoteHost{{ID: "mini", Name: "Mini", ServerID: "srv-mini", Status: RemoteOffline, Sessions: []protocol.SessionSnapshot{controlSession("far-back", "x", 1)}}}
	rows := BuildControlArchive([]protocol.TaskRecord{
		archivedTask("self", "a", 5), archivedTask("self", "back", 30), archivedTask("self", "", 1),
		archivedTask("srv-mini", "a", 7), archivedTask("srv-mini", "far-back", 7), archivedTask("srv-gone", "b", 8, func(r *protocol.TaskRecord) { r.HostOffline = true }),
		archivedTask("srv-first", "moved", 10, func(r *protocol.TaskRecord) { r.ContinuedOn = "srv-mini" }),
	}, "self", workspaces, sessions, remote)
	// Two hosts can have a session of the same ID. One that goes on again is no part of the archive, and neither is a side chat or a task that never had a session.
	wantKeys(t, "archive", rows, "archived:just", "archived:a", "archived:mini:a", "archived:srv-gone:b", "archived:in-old", "archived:mini:moved")
	for _, r := range rows {
		if r.Status != protocol.TaskArchived || !r.In(ControlAll) || !r.In(ControlArchived) || r.In(ControlDone) || r.Session.ID == "" || r.At.IsZero() {
			t.Fatalf("row = %+v", r)
		}
	}
	if r := rows[1]; r.HostID != "" || r.Workspace.ProjectID != "kaji" {
		t.Fatalf("the active host's row = %+v", r)
	}
	if r := rows[2]; r.HostName != "Mini" || !r.Offline {
		t.Fatalf("a listed host's row = %q offline %v", r.HostName, r.Offline)
	}
	if r := rows[3]; r.HostName != "Host srv-gone" || !r.Offline {
		t.Fatalf("the row of a host the app does not list = %q offline %v", r.HostName, r.Offline)
	}
}

func TestControlArchiveKeepsWhatAHostSaidLast(t *testing.T) {
	known := []protocol.TaskRecord{archivedTask("one", "gone", 9), archivedTask("two", "kept", 9)}
	newer := archivedTask("three", "c", 1)
	got := mergeArchive(known, [][]protocol.TaskRecord{{archivedTask("one", "a", 3), archivedTask("three", "c", 5)}, {newer}}, []string{"one", "three"})
	var ids []string
	for _, r := range got {
		ids = append(ids, r.SessionID)
	}
	if len(got) != 3 || ids[0] != "a" || ids[1] != "c" || ids[2] != "kept" || !got[1].UpdatedAt.Equal(newer.UpdatedAt) {
		t.Fatalf("merged = %v", ids)
	}
}

// Every row has one status, and the numbers of the statuses add up to that of all.
func TestControlCountsAddUp(t *testing.T) {
	later := controlNow.Add(time.Hour)
	spaces := controlSpaces("ask", "run", "new", "read", "err", "limit", "empty", "later", "m")
	spaces[7].SnoozedUntil = &later
	var sessions []protocol.SessionSnapshot
	for i, change := range []func(*protocol.SessionSnapshot){
		asksAgo("p", 1), working, unread(protocol.AttentionFinished, 1), func(*protocol.SessionSnapshot) {},
		func(a *protocol.SessionSnapshot) { a.Status = protocol.SessionStatusError },
		func(a *protocol.SessionSnapshot) {
			a.Status, a.UsageLimit = protocol.SessionStatusError, &protocol.SessionUsageLimit{RunID: "r", AutoResume: true, ResetAt: &later}
		},
		func(a *protocol.SessionSnapshot) { a.LastSequence = 0 }, working,
	} {
		sessions = append(sessions, controlSession("s-"+spaces[i].ID, spaces[i].ID, i, change))
	}
	missions := []protocol.BotItem{
		controlMission("queued", "", "queued", protocol.BotItemPlanned, 3), controlMission("stopped", "", "stopped", protocol.BotItemNeedsYou, 3),
		controlMission("review", "", "review", protocol.BotItemNeedsYou, 3), controlMission("closed", "m", "review", protocol.BotItemClosed, 3),
	}
	rows := buildControl(ControlInput{Workspaces: spaces, Sessions: sessions, Missions: missions})
	rows = append(rows, BuildControlArchive([]protocol.TaskRecord{archivedTask("self", "x", 1), archivedTask("far", "y", 1)}, "self", spaces, sessions, nil)...)
	counts := CountControl(rows)
	want := map[ControlFilter]int{ControlActive: 5, ControlAll: 13, ControlRunning: 3, ControlWaiting: 2, ControlDone: 4, ControlFailed: 2, ControlArchived: 2, ControlSnoozed: 1}
	sum := 0
	for _, f := range ControlStatuses {
		sum += counts[f]
		if n := len(ControlThreads(rows, f, nil)); n != counts[f] {
			t.Errorf("filter %q lists %d rows and counts %d", f, n, counts[f])
		}
	}
	if n := len(ControlThreads(rows, ControlActive, nil)); n != counts[ControlActive] {
		t.Errorf("filter %q lists %d rows and counts %d", ControlActive, n, counts[ControlActive])
	}
	if sum != counts[ControlAll] {
		t.Errorf("the statuses add up to %d of %d", sum, counts[ControlAll])
	}
	for f, n := range want {
		if counts[f] != n {
			t.Errorf("count of %q = %d, want %d", f, counts[f], n)
		}
	}
}

func TestControlArchiveIsEmptyOrNewestFirst(t *testing.T) {
	// BuildControlArchive empty fast-path & sorted ordering.
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	if got := BuildControlArchive(nil, "srv-1", []protocol.Workspace{{ID: "w1"}}, []protocol.SessionSnapshot{{ID: "s1", WorkspaceID: "w1"}}, nil); got != nil {
		t.Fatalf("empty BuildControlArchive = %+v, want nil", got)
	}
	archRows := BuildControlArchive([]protocol.TaskRecord{
		{ID: "r1", ServerID: "srv-1", SessionID: "s-old", WorkspaceID: "w1", Status: protocol.TaskArchived, UpdatedAt: now.Add(-time.Hour)},
		{ID: "r2", ServerID: "srv-1", SessionID: "s-new", WorkspaceID: "w1", Status: protocol.TaskArchived, UpdatedAt: now},
	}, "srv-1", []protocol.Workspace{{ID: "w1", ProjectID: "p1"}}, nil, nil)
	if len(archRows) != 2 || archRows[0].Session.ID != "s-new" || archRows[1].Session.ID != "s-old" {
		t.Fatalf("BuildControlArchive order = %+v", archRows)
	}
}

func TestARemovedComputerTakesItsArchiveAlong(t *testing.T) {
	app, s := startDictationWithToasts(t)
	app.Post(func() {
		s.SinglePane.Set(true)
		s.Hosts.Set([]HostEntry{{ID: "far", Name: "Studio", URL: "ws://127.0.0.1:1/ws"}})
		s.ActiveHostID.Set("far")
		s.Control.archive.records.Set([]protocol.TaskRecord{archivedTask("srv-far", "a", 5)})
	})
	app.Settle()
	if n := len(s.Control.Archive.Get()); n != 1 {
		t.Fatalf("%d archived tasks before the computer is removed", n)
	}
	app.Post(func() { s.RemoveHost("far") })
	app.Settle()
	if rows := s.Control.Archive.Get(); len(rows) != 0 {
		t.Fatalf("a removed computer still lists %q", rows[0].Session.Title)
	}
}
