//go:build !js

package store

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// quietScheduleRun is ScheduleRun.Quiet in SQL, and true for a skipped run too. It is NULL for a record that does not parse.
const quietScheduleRun = `CASE WHEN json_valid(data) THEN json_extract(data, '$.status') = 'skipped'
	OR (json_extract(data, '$.status') = 'completed' AND ifnull(json_extract(data, '$.silent'), 0) AND NOT ifnull(json_extract(data, '$.notified'), 0)) END`

// ListScheduleResults returns the newest runs of all schedules since then that had something to report, at most limit, and how many others had nothing.
func (s *Store) ListScheduleResults(since time.Time, limit int) (runs []protocol.ScheduleRun, quiet int, err error) {
	from := since.UnixNano()
	if err := s.roDB().QueryRow(`SELECT count(*) FROM schedule_runs WHERE started_at >= ? AND `+quietScheduleRun, from).Scan(&quiet); err != nil {
		return nil, 0, err
	}
	rows, err := s.roDB().Query(`SELECT id, data FROM schedule_runs WHERE started_at >= ? AND NOT `+quietScheduleRun+` ORDER BY started_at DESC LIMIT ?`, from, limit)
	if err != nil {
		return nil, 0, err
	}
	runs, err = scanJSONRows[protocol.ScheduleRun](s, "schedule_runs", rows)
	return runs, quiet, err
}
