package protocol

import "time"

const (
	MsgScheduleResultsReq  = "schedule.results.request"
	MsgScheduleResultsResp = "schedule.results.response"

	// MaxScheduleResults is how many runs one answer holds.
	MaxScheduleResults = 100
	// ScheduleResultsPeriod is how far an answer looks back.
	ScheduleResultsPeriod = 7 * 24 * time.Hour
)

// ScheduleResults are the latest runs of all schedules that have something to tell, the newest first. Their Summary is a preview of the answer without its Markdown, and their WorkspaceID the workspace of their session. Daemons that answer the request advertise ServerFeatures.ScheduleResults.
type ScheduleResults struct {
	Runs []ScheduleRun `json:"runs"`
	// Quiet is how many other runs of the period had nothing to report: a check before them skipped them, or a silent one ended without a notice.
	Quiet int `json:"quiet,omitempty"`
}
