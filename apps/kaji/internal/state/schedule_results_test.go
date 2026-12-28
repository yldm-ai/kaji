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
