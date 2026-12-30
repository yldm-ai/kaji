package protocol

import (
	"cmp"
	"slices"
	"time"
)

// What an arena finds out: whether each entry passes a check, and whose results people keep.
const (
	MsgArenaCheckReq      = "arena.check.request"
	MsgArenaCheckResp     = "arena.check.response"
	MsgArenaStandingsReq  = "arena.standings.request"
	MsgArenaStandingsResp = "arena.standings.response"
)

// States of an entry's check; empty means that the entry's session has not finished its turn yet.
const (
	ArenaCheckRunning = "running"
	ArenaCheckPassed  = "passed"
	ArenaCheckFailed  = "failed"
)

// Why a check has no verdict on the work. Its Status is ArenaCheckFailed then, which is all that an older app knows.
const (
	ArenaCheckTimedOut   = "timed-out"
	ArenaCheckNotStarted = "not-started"
)

// MaxArenaCheckCommand bounds an arena's check command.
const MaxArenaCheckCommand = 4000

// ArenaCheck is a command that judges an entry's work, such as the project's tests, and its latest outcome. It runs in the entry's folder each time its session finishes a turn.
type ArenaCheck struct {
	Command string `json:"command"`
	Status  string `json:"status,omitempty"` // ArenaCheckRunning | ArenaCheckPassed | ArenaCheckFailed
	// ExitCode is -1 for a command that could not start, ran out of time or was ended by a signal.
	ExitCode int `json:"exitCode,omitempty"`
	// Unfinished is ArenaCheckTimedOut or ArenaCheckNotStarted for a check that says nothing about the work, and empty for one that ran to its end.
	Unfinished string `json:"unfinished,omitempty"`
	// Output is the end of what the command printed.
	Output     string     `json:"output,omitempty"`
	DurationMs int64      `json:"durationMs,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Equal reports whether both say the same.
func (c *ArenaCheck) Equal(o *ArenaCheck) bool {
	if c == nil || o == nil {
		return c == o
	}
	a, b := *c, *o
	sameTime := a.FinishedAt == nil && b.FinishedAt == nil || a.FinishedAt != nil && b.FinishedAt != nil && a.FinishedAt.Equal(*b.FinishedAt)
	a.FinishedAt, b.FinishedAt = nil, nil
	return sameTime && a == b
}

// Outcome is the check's status, or why it has none that judges the work.
func (c *ArenaCheck) Outcome() string {
	if c == nil {
		return ""
	}
	return cmp.Or(c.Unfinished, c.Status)
}

// ArenaCheckRequest runs an entry's check again.
type ArenaCheckRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// ArenaEntry is one agent's part in a decided arena.
type ArenaEntry struct {
	WorkspaceID string `json:"workspaceId"`
	Provider    string `json:"provider"`
	Model       string `json:"model,omitempty"`
	// Check is the ArenaCheck.Outcome of the entry when the arena was decided, empty without one.
	Check string `json:"check,omitempty"`
	Kept  bool   `json:"kept,omitempty"`
}

// ArenaResult records a decided arena: who took part and whose work was kept. It holds no prompt.
type ArenaResult struct {
	GroupID   string       `json:"groupId"`
	ProjectID string       `json:"projectId,omitempty"`
	DecidedAt time.Time    `json:"decidedAt"`
	Entries   []ArenaEntry `json:"entries"`
}

// ArenaStandingsRequest asks how agents did in the decided arenas of a project, or of all with an empty id.
type ArenaStandingsRequest struct {
	ProjectID string `json:"projectId,omitempty"`
}

// ArenaStanding is how a model of a provider did.
type ArenaStanding struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Entered  int    `json:"entered"`
	Kept     int    `json:"kept"`
	// Checked counts the entries with a check that ran to its end, Passed those that passed it.
	Checked int `json:"checked,omitempty"`
	Passed  int `json:"passed,omitempty"`
}

// ArenaStandings counts results per provider and model, the most kept share first. An arena that the same model entered twice counts it twice, and one with a single entry says nothing.
func ArenaStandings(results []ArenaResult) []ArenaStanding {
	out := []ArenaStanding{}
	at := map[[2]string]int{}
	for _, r := range results {
		if len(r.Entries) < 2 {
			continue
		}
		for _, e := range r.Entries {
			key := [2]string{e.Provider, e.Model}
			i, ok := at[key]
			if !ok {
				i = len(out)
				at[key] = i
				out = append(out, ArenaStanding{Provider: e.Provider, Model: e.Model})
			}
			s := &out[i]
			s.Entered++
			if e.Kept {
				s.Kept++
			}
			if e.Check == ArenaCheckPassed || e.Check == ArenaCheckFailed {
				s.Checked++
			}
			if e.Check == ArenaCheckPassed {
				s.Passed++
			}
		}
	}
	slices.SortStableFunc(out, func(a, b ArenaStanding) int {
		return cmp.Or(
			cmp.Compare(b.Kept*a.Entered, a.Kept*b.Entered),
			cmp.Compare(b.Entered, a.Entered),
			cmp.Compare(a.Provider, b.Provider),
			cmp.Compare(a.Model, b.Model),
		)
	})
	return out
}

const (
	MsgArenaLaunchReq  = "arena.launch.request"
	MsgArenaLaunchResp = "arena.launch.response"
	MsgArenaAdoptReq   = "arena.adopt.request"
	MsgArenaAdoptResp  = "arena.adopt.response"
)

type ArenaSlot struct {
	Provider       string `json:"provider"`
	Model          string `json:"model,omitempty"`
	Mode           string `json:"mode,omitempty"`
	ThinkingOption string `json:"thinkingOption,omitempty"`
	Label          string `json:"label,omitempty"`
}

type ArenaLaunchRequest struct {
	Rules           []AppliedRule       `json:"rules,omitempty"`
	Attachments     []SessionAttachment `json:"attachments,omitempty"`
	IdempotencyKey  string              `json:"idempotencyKey,omitempty"`
	BaseWorkspaceID string              `json:"baseWorkspaceId,omitempty"`
	Cwd             string              `json:"cwd,omitempty"`
	Title           string              `json:"title,omitempty"`
	Prompt          string              `json:"prompt"`
	BaseBranch      string              `json:"baseBranch,omitempty"`
	Slots           []ArenaSlot         `json:"slots"`
	// Check is a command that judges each entry's work (ArenaCheck).
	Check string `json:"check,omitempty"`
}

type ArenaLane struct {
	Workspace Workspace        `json:"workspace"`
	Session   *SessionSnapshot `json:"session,omitempty"`
}

type ArenaLaneFailure struct {
	Index int    `json:"index"`
	Label string `json:"label"`
	Error string `json:"error"`
	// Final marks a failure that launching again with the same key only repeats.
	Final bool `json:"final,omitempty"`
}

type ArenaLaunchResponse struct {
	Failures []ArenaLaneFailure `json:"failures,omitempty"`
	GroupID  string             `json:"groupId"`
	Prompt   string             `json:"prompt"`
	Lanes    []ArenaLane        `json:"lanes"`
}

type ArenaAdoptRequest struct {
	WinnerWorkspaceID string `json:"winnerWorkspaceId"`
	ArchiveLosers     bool   `json:"archiveLosers"`
}

type ArenaAdoptResponse struct {
	WinnerWorkspaceID string   `json:"winnerWorkspaceId"`
	MergedBranch      string   `json:"mergedBranch,omitempty"`
	TargetCwd         string   `json:"targetCwd,omitempty"`
	ArchivedIDs       []string `json:"archivedIds,omitempty"`
	Message           string   `json:"message"`
}
