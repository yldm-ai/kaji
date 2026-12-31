//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The history under the schedules is of the schedule it was asked for: another one's does not stay when the new one cannot be read, and the user is told.
func TestAScheduleShowsItsOwnRuns(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgScheduleLogsReq, []protocol.ScheduleRun{{ID: "run-1", ScheduleID: "nightly"}})
	s.LoadScheduleRuns("nightly")
	app.WaitUntil(5*time.Second, func() bool { return len(s.ScheduleRuns.GetUntracked()) == 1 })

	told := countToasts(s)
	d.fail("disk is gone", protocol.MsgScheduleLogsReq)
	s.LoadScheduleRuns("nightly")
	settleAnswers(app)
	if got := s.ScheduleRuns.GetUntracked(); len(got) != 1 || told() != 0 {
		t.Errorf("after a failed refresh there are %d runs and %d messages", len(got), told())
	}
	s.LoadScheduleRuns("weekly")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgScheduleLogsReq) == 3 })
	settleAnswers(app)
	if got := s.ScheduleRuns.GetUntracked(); len(got) != 0 || told() != 1 {
		t.Errorf("the weekly schedule shows %+v, with %d messages", got, told())
	}

	d.fail("", protocol.MsgScheduleLogsReq)
	s.LoadScheduleRuns("nightly")
	app.WaitUntil(5*time.Second, func() bool { return len(s.ScheduleRuns.GetUntracked()) == 1 })
	s.swapHostLists("other")
	if got := s.ScheduleRuns.GetUntracked(); len(got) != 0 {
		t.Errorf("the next computer shows %+v", got)
	}
}
