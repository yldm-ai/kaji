package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestScheduleResultsStandUnderTheirDay(t *testing.T) {
	at := func(day, hour int) protocol.ScheduleRun {
		return protocol.ScheduleRun{StartedAt: time.Date(2026, 12, day, hour, 0, 0, 0, time.Local).UTC()}
	}
	days := scheduleResultDays([]protocol.ScheduleRun{at(28, 9), at(28, 0), at(27, 23), at(25, 12)})
	if len(days) != 3 || days[0].Key != "2026-12-28" || len(days[0].Runs) != 2 || days[1].Key != "2026-12-27" || len(days[1].Runs) != 1 || days[2].Key != "2026-12-25" {
		t.Errorf("days: %+v", days)
	}
	if scheduleResultDays(nil) != nil {
		t.Error("a day without runs")
	}
}

func TestScheduleRunsThatWaitComeFirst(t *testing.T) {
	run := func(id, session, status string) protocol.ScheduleRun {
		return protocol.ScheduleRun{ID: id, SessionID: session, Status: status}
	}
	days := []ScheduleResultDay{
		{Key: "2026-12-28", Runs: []protocol.ScheduleRun{run("asks", "s1", protocol.ScheduleRunRunning), run("works", "s2", protocol.ScheduleRunRunning), run("broke", "s3", protocol.ScheduleRunFailed)}},
		{Key: "2026-12-27", Runs: []protocol.ScheduleRun{run("broke-before", "s3", protocol.ScheduleRunFailed), run("never-began", "", protocol.ScheduleRunFailed)}},
		{Key: "2026-12-26", Runs: []protocol.ScheduleRun{run("done", "s1", protocol.ScheduleRunCompleted), run("seen", "", protocol.ScheduleRunFailed)}},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "s1", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "s2", Status: protocol.SessionStatusRunning},
		{ID: "s3", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError},
	}
	got := ""
	for _, d := range scheduleResultSections(days, sessions, []protocol.Schedule{{ID: "nightly", Trouble: &protocol.ScheduleTrouble{RunID: "never-began"}}, {ID: "fine"}}) {
		got += d.Key + ":"
		for _, r := range d.Runs {
			got += " " + r.ID
		}
		got += "\n"
	}
	if want := "waiting: asks broke never-began\n2026-12-28: works\n2026-12-27: broke-before\n2026-12-26: done seen\n"; got != want {
		t.Errorf("sections:\n%swant:\n%s", got, want)
	}
}

func TestScheduleRunOpensInItsWorkspace(t *testing.T) {
	sessions := []protocol.SessionSnapshot{{ID: "s1", WorkspaceID: "w1"}, {ID: "s2"}}
	schedules := []protocol.Schedule{{ID: "here", WorkspaceID: "w1"}, {ID: "folder"}}
	for _, c := range []struct {
		name string
		run  protocol.ScheduleRun
		want bool
	}{
		{"never began", protocol.ScheduleRun{ScheduleID: "here"}, false},
		{"in a workspace", protocol.ScheduleRun{ScheduleID: "folder", SessionID: "s1"}, true},
		{"in a folder", protocol.ScheduleRun{ScheduleID: "here", SessionID: "s2"}, false},
		{"archived", protocol.ScheduleRun{ScheduleID: "here", SessionID: "s3"}, true},
		{"archived with a workspace of its own", protocol.ScheduleRun{ScheduleID: "folder", SessionID: "s3", WorkspaceID: "w2"}, true},
		{"archived in a folder", protocol.ScheduleRun{ScheduleID: "folder", SessionID: "s3"}, false},
	} {
		if got := scheduleRunOpens(c.run, sessions, schedules); got != c.want {
			t.Errorf("%s: opens %v", c.name, got)
		}
	}
}
