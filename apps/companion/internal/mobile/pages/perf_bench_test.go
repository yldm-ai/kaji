//go:build !js

package pages

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkPhoneControlFrozen500 measures controlView.frozen and controlFront on 500 control rows & 100 deck items.
func BenchmarkPhoneControlFrozen500(b *testing.B) {
	rows := make([]state.ControlRow, 500)
	updated := make([]state.ControlRow, 500)
	for i := range 500 {
		rows[i] = state.ControlRow{Key: fmt.Sprintf("row-%04d", i)}
		updated[i] = state.ControlRow{Key: fmt.Sprintf("row-%04d", 499-i)}
	}
	tasks := make([]state.HomeDispatch, 100)
	updatedTasks := make([]state.HomeDispatch, 100)
	for i := range 100 {
		tasks[i] = state.HomeDispatch{Key: fmt.Sprintf("task-%04d", i)}
		updatedTasks[i] = state.HomeDispatch{Key: fmt.Sprintf("task-%04d", 99-i)}
	}
	deck := make([]state.ControlRequest, 100)
	lastDeck := make([]state.ControlRequest, 100)
	for i := range 100 {
		lastDeck[i] = state.ControlRequest{Key: fmt.Sprintf("req-%04d", i)}
		deck[i] = state.ControlRequest{Key: fmt.Sprintf("req-%04d", 99-i)}
	}
	v := controlView{Rows: rows, Tasks: tasks, Deck: lastDeck, Front: "req-missing"}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		f := v.frozen(updated, updatedTasks)
		front := controlFront(v, deck, "req-also-missing")
		if len(f.Rows) != 500 || front == "" {
			b.Fatal("unexpected result")
		}
	}
}

func TestPhoneControlFrozenAndFront(t *testing.T) {
	v := controlView{
		Rows:  []state.ControlRow{{Key: "a", Kind: state.AttentionIdle}, {Key: "b", Kind: state.AttentionIdle}},
		Tasks: []state.HomeDispatch{{Key: "t1", Text: "old"}},
		Deck:  []state.ControlRequest{{Key: "d1"}, {Key: "d2"}, {Key: "d3"}},
		Front: "d2",
	}
	f := v.frozen(
		[]state.ControlRow{{Key: "b", Kind: state.AttentionWorking}, {Key: "b", Kind: state.AttentionFailed}},
		[]state.HomeDispatch{{Key: "t1", Text: "new"}},
	)
	if f.Rows[0].Key != "a" || f.Rows[0].Kind != state.AttentionIdle || f.Rows[1].Kind != state.AttentionWorking || f.Tasks[0].Text != "new" {
		t.Fatalf("unexpected frozen view: %+v", f)
	}
	if got := controlFront(v, []state.ControlRequest{{Key: "d3"}, {Key: "d1"}}, ""); got != "d3" {
		t.Fatalf("controlFront = %q, want d3", got)
	}
}

func seedControlPageBench(b *testing.B, nActive int) (*core.Scope, *state.AppState, *controlPage, []protocol.SessionSnapshot) {
	b.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	navigation.Mount(s)
	s.ConnStatus.Set("connected")
	projects := make([]protocol.Project, 10)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("proj-%02d", i), Name: fmt.Sprintf("Project %02d", i)}
	}
	now := time.Now()
	workspaces := make([]protocol.Workspace, nActive)
	sessions := make([]protocol.SessionSnapshot, nActive)
	longAssistant := strings.Repeat("Investigated the streaming render path and verified that layout stays stable across turns. ", 6)
	for i := range nActive {
		wsID := fmt.Sprintf("ws-%04d", i)
		workspaces[i] = protocol.Workspace{
			ID:        wsID,
			ProjectID: projects[i%len(projects)].ID,
			Title:     fmt.Sprintf("Task %04d optimize pipeline", i),
			Branch:    fmt.Sprintf("perf/task-%04d", i),
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
		st := protocol.SessionStatusIdle
		if i%10 == 0 {
			st = protocol.SessionStatusRunning
		}
		sessions[i] = protocol.SessionSnapshot{
			ID:                fmt.Sprintf("se-%04d", i),
			WorkspaceID:       wsID,
			Title:             fmt.Sprintf("Session %04d", i),
			Provider:          "claude",
			Status:            st,
			LastUserText:      fmt.Sprintf("Please profile workload %04d and fix allocations", i),
			LastAssistantText: longAssistant,
			UpdatedAt:         now.Add(-time.Duration(i) * time.Minute),
		}
	}
	s.Projects.Set(projects)
	s.Workspaces.Set(workspaces)
	s.Sessions.Set(sessions)
	cp := newControlPage(cx, s)
	_ = cp.view()
	return cx, s, cp, sessions
}

// BenchmarkPhoneControlBuild500Rows measures controlPage.build() / wanted() over 500 active rows.
func BenchmarkPhoneControlBuild500Rows(b *testing.B) {
	_, _, cp, _ := seedControlPageBench(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		v := cp.build()
		if len(v.Rows) == 0 {
			b.Fatal("expected rows")
		}
	}
}

// BenchmarkPhoneControlSearch500Rows measures controlPage.matches() searching across 500 active rows.
func BenchmarkPhoneControlSearch500Rows(b *testing.B) {
	_, _, cp, _ := seedControlPageBench(b, 500)
	cp.query.Set("workload 0499")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		hits := cp.matches()
		if len(hits) != 1 {
			b.Fatalf("got %d hits, want 1", len(hits))
		}
	}
}

// BenchmarkPhoneControlWhen measures controlWhen timestamp formatting across today, yesterday, weekday, and older dates.
func BenchmarkPhoneControlWhen(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	now := time.Date(2026, 12, 28, 15, 30, 0, 0, time.Local)
	times := []time.Time{
		now.Add(-20 * time.Minute),
		now.Add(-24 * time.Hour),
		now.Add(-3 * 24 * time.Hour),
		now.Add(-20 * 24 * time.Hour),
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, at := range times {
			sink = controlWhen(cx, at, now)
		}
	}
	if sink == "" {
		b.Fatal("empty")
	}
}

func TestPass12ControlParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)

	// 1. controlWhen parity across hours, midnight, yesterday, weekday, older dates.
	now := time.Date(2026, 12, 28, 15, 30, 0, 0, time.Local)
	for _, at := range []time.Time{
		{},
		time.Date(2026, 12, 28, 0, 5, 0, 0, time.Local),
		time.Date(2026, 12, 28, 9, 9, 0, 0, time.Local),
		time.Date(2026, 12, 28, 15, 30, 0, 0, time.Local),
		time.Date(2026, 12, 28, 23, 59, 0, 0, time.Local),
		now.Add(-24 * time.Hour),
		now.Add(-3 * 24 * time.Hour),
		now.Add(-20 * 24 * time.Hour),
	} {
		got := controlWhen(cx, at, now)
		if at.IsZero() {
			if got != "" {
				t.Errorf("controlWhen(zero) = %q, want empty", got)
			}
			continue
		}
		if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
			want := fmt.Sprintf("%d:%02d", at.Hour(), at.Minute())
			if got != want {
				t.Errorf("controlWhen(%v) = %q, want %q", at, got, want)
			}
		} else if got == "" {
			t.Errorf("controlWhen(%v) returned empty", at)
		}
	}

	// 2. cutArchivePair parity.
	rows := []state.ControlRow{
		{Key: "a1", Status: protocol.TaskDone},
		{Key: "a2", Status: protocol.TaskArchived},
	}
	arch := []state.ControlRow{
		{Key: "r1", Status: protocol.TaskArchived},
		{Key: "r2", Status: protocol.TaskArchived},
		{Key: "r3", Status: protocol.TaskArchived},
	}
	gotRows, gotMore := cutArchivePair(rows, arch, 2)
	if len(gotRows) != 3 || gotMore != 2 || gotRows[0].Key != "a1" || gotRows[1].Key != "a2" || gotRows[2].Key != "r1" {
		t.Fatalf("cutArchivePair = (%+v, %d)", gotRows, gotMore)
	}

	// 3. unsentScanner oldest-entry priority parity across session & workspace targets.
	app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	navigation.Mount(app)
	app.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "se-1", WorkspaceID: "ws-1"},
		{ID: "se-2", WorkspaceID: "ws-2"},
	})
	entries := []state.OutboxEntry{
		{ID: "o1", WorkspaceID: "ws-1", Text: "first workspace msg"},
		{ID: "o2", SessionID: "se-1", Text: "later session msg"},
		{ID: "o3", SessionID: "se-2", Text: "session two msg"},
	}
	idx := buildHostUnsentIndex(app, "", entries)
	if got := idx.lookup("se-1", "ws-1"); got != "first workspace msg" {
		t.Errorf("unsent lookup(se-1, ws-1) = %q, want oldest entry %q", got, "first workspace msg")
	}
	if got := idx.lookup("", "ws-2"); got != "session two msg" {
		t.Errorf("unsent lookup('', ws-2) = %q, want %q", got, "session two msg")
	}
	if got := idx.lookup("se-3", "ws-3"); got != "" {
		t.Errorf("unsent lookup(se-3, ws-3) = %q, want empty", got)
	}

	// 4. aboveKeysEqual parity.
	v1 := controlView{
		Deck:   []state.ControlRequest{{Key: "d1"}},
		Front:  "d1",
		Alerts: []state.AutomationAlert{{AutomationAlert: protocol.AutomationAlert{ID: "al1"}}},
		Tasks:  []state.HomeDispatch{{Key: "t1"}},
	}
	v2 := v1
	if !aboveKeysEqual(v1, v2) {
		t.Fatal("expected aboveKeysEqual(v1, v2) == true")
	}
	v3 := v1
	v3.Tasks = []state.HomeDispatch{{Key: "t2"}}
	if aboveKeysEqual(v1, v3) {
		t.Fatal("expected aboveKeysEqual(v1, v3) == false")
	}
}

func TestPass18ActivityFromParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)
	app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	navigation.Mount(app)
	cp := newControlPage(cx, app)

	now := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	rows := []state.ControlRow{
		{Key: "wait-late", Status: protocol.TaskNeedsInput, Kind: state.AttentionPermission, At: now.Add(-1 * time.Minute)},
		{Key: "wait-early", Status: protocol.TaskNeedsInput, Kind: state.AttentionQuestion, At: now.Add(-5 * time.Minute)},
		{Key: "wait-carded", Status: protocol.TaskNeedsInput, Kind: state.AttentionPermission, At: now.Add(-10 * time.Minute)},
		{Key: "archived", Status: protocol.TaskArchived, Kind: state.AttentionIdle, At: now},
		{Key: "snoozed", Status: protocol.TaskDone, Kind: state.AttentionSnoozed, At: now},
		{Key: "fail-1", Status: protocol.TaskFailed, Kind: state.AttentionFailed, At: now.Add(-2 * time.Minute)},
		{Key: "unread-1", Status: protocol.TaskDone, Kind: state.AttentionReady, At: now.Add(-3 * time.Minute)},
		{Key: "run-unpinned", Status: protocol.TaskRunning, Kind: state.AttentionWorking, At: now.Add(-4 * time.Minute)},
		{Key: "run-pinned", Status: protocol.TaskRunning, Kind: state.AttentionWorking, Workspace: protocol.Workspace{Pinned: true}, At: now.Add(-6 * time.Minute)},
		{Key: "done-old", Status: protocol.TaskDone, Kind: state.AttentionIdle, At: now.Add(-30 * time.Minute)},
		{Key: "done-tie-1", Status: protocol.TaskDone, Kind: state.AttentionIdle, At: now.Add(-2 * time.Minute)},
		{Key: "done-tie-2", Status: protocol.TaskDone, Kind: state.AttentionIdle, At: now.Add(-2 * time.Minute)},
		{Key: "done-newest", Status: protocol.TaskDone, Kind: state.AttentionIdle, At: now.Add(-1 * time.Minute)},
		{Key: "done-pinned", Status: protocol.TaskDone, Kind: state.AttentionIdle, Workspace: protocol.Workspace{Pinned: true}, At: now.Add(-2 * time.Minute)},
	}
	deck := []state.ControlRequest{{Key: "req-1", Row: "wait-carded"}}

	want := cp.activity(state.ControlThreads(rows, state.ControlNow, deck))
	got := cp.activityFrom(rows, deck)
	if len(got) != len(want) {
		t.Fatalf("len(activityFrom) = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Key != want[i].Key {
			t.Fatalf("activityFrom[%d].Key = %q, want %q", i, got[i].Key, want[i].Key)
		}
	}
}
