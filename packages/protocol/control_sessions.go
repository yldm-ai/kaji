package protocol

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

// Reasons a session counts as stuck.
const (
	// StuckNoAnswer is a session that has waited for an answer for control_center.needs_input_after.
	StuckNoAnswer = "no_answer"
	// StuckNoProgress is a session that works or waits, and has shown no progress for control_center.no_progress_after.
	StuckNoProgress = "no_progress"
	// StuckStopped is a session that stopped that long ago in the middle of a phase, without saying that it is done.
	StuckStopped = "stopped"
)

// ControlStuck says why a session is stuck.
type ControlStuck struct {
	Reason string `json:"reason"`
	// Since is when the wait began.
	Since time.Time `json:"since"`
	// Text says it in one sentence.
	Text string `json:"text"`
}

// ControlSessionsRequest chooses the sessions to report; the zero value reports all that are not archived, with what git says.
type ControlSessionsRequest struct {
	// SessionIDs are IDs or the start of one.
	SessionIDs []string `json:"sessionIds,omitempty"`
	// Host is the name, the host ID or the server ID of a host.
	Host string `json:"host,omitempty"`
	// States are HookState constants.
	States []string `json:"states,omitempty"`
	// Stuck and NeedsInput leave only the sessions that are stuck, or have a permission request or a question open.
	Stuck      bool `json:"stuck,omitempty"`
	NeedsInput bool `json:"needsInput,omitempty"`
	// Local asks for the daemon's own sessions only, as the control center does with its hosts.
	Local bool `json:"local,omitempty"`
	// Archived reports the archived sessions too. An offline host's are not known.
	Archived bool `json:"archived,omitempty"`
	// Brief leaves out what git says, for a list that is read again and again.
	Brief bool `json:"brief,omitempty"`
}

// ControlSessionsResponse has one report for each session, the ones that wait for somebody or are stuck first and the finished ones last.
type ControlSessionsResponse struct {
	Sessions []ControlSessionReport `json:"sessions"`
	// NeedsInputAfterSeconds and NoProgressAfterSeconds are the times after which a session counts as stuck, 0 for never.
	NeedsInputAfterSeconds int64 `json:"needsInputAfterSeconds"`
	NoProgressAfterSeconds int64 `json:"noProgressAfterSeconds"`
}

// ControlSessionReport is everything the control center knows of one session. What is not known is left out.
type ControlSessionReport struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title,omitempty"`
	// Summary says in plain words what the session does, how far it is, what it needs and what is wrong.
	Summary string `json:"summary"`

	HostID   string `json:"hostId,omitempty"`
	ServerID string `json:"serverId,omitempty"`
	HostName string `json:"hostName"`
	// HostOffline says that all of this is the last known state.
	HostOffline bool `json:"hostOffline,omitempty"`
	// Incomplete says why a part of the report is missing.
	Incomplete string `json:"incomplete,omitempty"`

	// TaskKey is the task the session is registered for.
	TaskKey         string `json:"taskKey,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"`
	Provider        string `json:"provider"`
	Model           string `json:"model,omitempty"`

	WorkspaceID string `json:"workspaceId,omitempty"`
	// Repository is the GitHub repository as owner/name.
	Repository string `json:"repository,omitempty"`
	Branch     string `json:"branch,omitempty"`
	BaseBranch string `json:"baseBranch,omitempty"`
	// Directory is where the session works, and Worktree says that it is a worktree of its own.
	Directory string `json:"directory,omitempty"`
	Worktree  bool   `json:"worktree,omitempty"`

	// State is one of the HookState constants: what the session does as the daemon sees it.
	State string `json:"state"`
	// Over says that nothing goes on in the session but what it left running, such as a development server (SessionOver). An older Kaji leaves it out.
	Over bool `json:"over,omitempty"`
	// HeldUntil is when a session goes on by itself that the daily budget of automations holds.
	HeldUntil *time.Time `json:"heldUntil,omitempty"`
	// Phase is one of SessionPhases. PhaseReported says that the session named it; otherwise it is what its tool calls look like.
	Phase         string `json:"phase,omitempty"`
	PhaseReported bool   `json:"phaseReported,omitempty"`
	// Activity is what the session does at the moment, in one line.
	Activity string `json:"activity,omitempty"`
	Percent  *int   `json:"percent,omitempty"`
	Step     int    `json:"step,omitempty"`
	Steps    int    `json:"steps,omitempty"`
	// WaitingFor is what a session between turns goes on after.
	WaitingFor string `json:"waitingFor,omitempty"`
	// ProgressAt is the last sign of progress (ControlSession.ProgressAt), ReportedAt the last report of the session itself, and LastActivityAt the last output or tool call.
	ProgressAt          *time.Time `json:"progressAt,omitempty"`
	ProgressAgeSeconds  *int64     `json:"progressAgeSeconds,omitempty"`
	ReportedAt          *time.Time `json:"reportedAt,omitempty"`
	LastActivityAt      *time.Time `json:"lastActivityAt,omitempty"`
	LastActivitySeconds *int64     `json:"lastActivityAgeSeconds,omitempty"`
	// UpdatedAt is when the session's record last changed. An offline host's sessions have none.
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`

	// Needs is what the session needs from somebody, the oldest first.
	Needs []ControlNeed `json:"needs,omitempty"`
	// PullRequests are the change requests the session opened, and the one of its branch.
	PullRequests []ControlSessionPullRequest `json:"pullRequests,omitempty"`
	Tests        *SessionTestResults         `json:"tests,omitempty"`
	Git          *ControlSessionGit          `json:"git,omitempty"`

	// Work sums up what the finished turns took. An offline host's sessions have none.
	Work *SessionWork `json:"work,omitempty"`

	// Error is why the last turn failed.
	Error string        `json:"error,omitempty"`
	Stuck *ControlStuck `json:"stuck,omitempty"`
	// Recheck says how often the daemon asked the session whether it still needs what it waits for.
	Recheck *SessionRecheck `json:"recheck,omitempty"`
}

// ControlNeed is one thing a session needs from somebody.
type ControlNeed struct {
	SessionNeed
	AgeSeconds int64 `json:"ageSeconds"`
	// RequestID is the permission request or the question to answer. Without one the session told of the need itself, and a message to it is the answer.
	RequestID string `json:"requestId,omitempty"`
	// List is where the request waits on the host of the session: ListPermit or ListQuestion. An older Kaji leaves it out.
	List string `json:"list,omitempty"`
	// Request is all of what is asked for, and Commands are how to answer it. Only events have them.
	Request  *ControlRequest  `json:"request,omitempty"`
	Commands *ControlCommands `json:"commands,omitempty"`
}

const (
	ListPermit   = "permit"   // kaji permit ls
	ListQuestion = "question" // kaji question ls, which has what a session said it needs as well
)

// ListedIn says which list of the host has n.
func (n ControlNeed) ListedIn() string {
	switch {
	case n.RequestID == "":
		return ListQuestion
	case n.List == "" && n.Kind == NeedApproval:
		return ListPermit
	case n.List == "":
		return ListQuestion
	}
	return n.List
}

// ControlRequest is a permission request, a form of questions or a plan as the session made it, so that it can be decided without a look at the session. Known secrets are masked.
type ControlRequest struct {
	// Tool is the tool that asks, and Command, File and Input are what it was called with. Input leaves out what Command says already.
	Tool        string         `json:"tool,omitempty"`
	Description string         `json:"description,omitempty"`
	Command     string         `json:"command,omitempty"`
	File        string         `json:"file,omitempty"`
	Input       map[string]any `json:"input,omitempty"`
	// Directory is where the session works.
	Directory string `json:"directory,omitempty"`
	// Reason is why the auto mode did not decide it.
	Reason    string                `json:"reason,omitempty"`
	Questions []SessionQuestionItem `json:"questions,omitempty"`
	Plan      string                `json:"plan,omitempty"`
	// Shortened says that a part was too long and is cut or left out.
	Shortened bool `json:"shortened,omitempty"`
}

// ControlCommands are command lines for the computer whose webhook sent the event.
type ControlCommands struct {
	Approve string `json:"approve,omitempty"`
	Deny    string `json:"deny,omitempty"`
	// Answer ends with ANSWER, which stands for the answer.
	Answer string `json:"answer,omitempty"`
}

// BriefNeeds returns needs without what only events have.
func BriefNeeds(needs []ControlNeed) []ControlNeed {
	out := slices.Clone(needs)
	for i := range out {
		out[i].Request, out[i].Commands = nil, nil
	}
	return out
}

// CommandArgument writes the ID of a session or a request as one argument of a command line that a person or a script runs. Other computers choose their IDs. ok is false for one that cannot be such an argument, or that would be read as an option.
func CommandArgument(id string) (arg string, ok bool) {
	if id == "" || id[0] == '-' {
		return "", false
	}
	arg, err := syntax.Quote(id, syntax.LangPOSIX)
	return arg, err == nil
}

// WithCommands returns needs of a session with the commands that answer them. on is the --on argument for its host with a leading space, empty for the computer itself.
func WithCommands(needs []ControlNeed, sessionID, on string) []ControlNeed {
	out := slices.Clone(needs)
	sessionID, ok := CommandArgument(sessionID)
	if !ok {
		return out
	}
	for i, n := range out {
		if n.RequestID != "" {
			if n.RequestID, ok = CommandArgument(n.RequestID); !ok {
				continue
			}
		}
		r := n.Request
		switch {
		case n.RequestID == "":
			out[i].Commands = &ControlCommands{Answer: "kaji send " + sessionID + on + " --no-wait ANSWER"}
		case r != nil && r.Plan != "":
			out[i].Commands = &ControlCommands{Approve: "kaji question approve " + sessionID + on + " --question " + n.RequestID, Deny: "kaji question decline " + sessionID + on + " --question " + n.RequestID}
		case r != nil && len(r.Questions) > 0:
			answers := strings.TrimSpace(strings.Repeat("ANSWER ", len(r.Questions)))
			out[i].Commands = &ControlCommands{Answer: "kaji question answer " + sessionID + on + " --question " + n.RequestID + " " + answers, Deny: "kaji question decline " + sessionID + on + " --question " + n.RequestID}
		case n.Kind == NeedApproval && (r == nil || r.Tool != ""):
			out[i].Commands = &ControlCommands{Approve: "kaji permit allow " + sessionID + " " + n.RequestID + on, Deny: "kaji permit deny " + sessionID + " " + n.RequestID + on}
		}
	}
	return out
}

// ControlSessionPullRequest is a change request of a session as it was last read.
type ControlSessionPullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Title  string `json:"title,omitempty"`
	// State is open, merged or closed; empty while the change request was not read yet.
	State string `json:"state,omitempty"`
	Draft bool   `json:"draft,omitempty"`
	// Checks is passing, failed, pending or none; empty when it is not known.
	Checks       string   `json:"checks,omitempty"`
	FailedChecks []string `json:"failedChecks,omitempty"`
	Review       string   `json:"review,omitempty"`
	// Conflict says that it cannot be merged into its base branch as it is.
	Conflict bool `json:"conflict,omitempty"`
	// BehindBase says that its base branch has commits that it does not have.
	BehindBase bool       `json:"behindBase,omitempty"`
	CheckedAt  *time.Time `json:"checkedAt,omitempty"`
}

// ControlSessionGit compares the session's directory with the base branch.
type ControlSessionGit struct {
	// CommitsAhead counts the commits since the branch left its base.
	CommitsAhead int `json:"commitsAhead"`
	// FilesChanged, Additions and Deletions compare the files with that point, whether committed or not.
	FilesChanged int `json:"filesChanged"`
	Additions    int `json:"additions"`
	Deletions    int `json:"deletions"`
	// Uncommitted counts the files with changes that are not committed, new ones too.
	Uncommitted int       `json:"uncommitted"`
	ReadAt      time.Time `json:"readAt"`
}

// Complete fills in what follows from the rest at now: the ages, whether the session is stuck, and the summary. progressAt is the last sign of progress that counts for the session, its own or that of the sessions it waits for. A zero needsAfter or progressAfter never calls a session stuck.
func (r *ControlSessionReport) Complete(now time.Time, progressAt *time.Time, needsAfter, progressAfter time.Duration) {
	r.ProgressAgeSeconds, r.LastActivitySeconds = ageSeconds(now, r.ProgressAt), ageSeconds(now, r.LastActivityAt)
	for i := range r.Needs {
		r.Needs[i].AgeSeconds = ageSecondsVal(now, r.Needs[i].Since)
	}
	r.Stuck = nil
	if len(r.Needs) > 0 && r.State != HookStateDone && r.State != HookStateFailed {
		r.Stuck = NoAnswer(r.Needs[0].Since, now, needsAfter)
		if r.Stuck != nil && r.Recheck != nil {
			r.Stuck.Text += " " + r.Recheck.Text(now)
		}
	}
	if r.Stuck == nil {
		r.Stuck = NoProgress(r.State, r.reportedPhase(), len(r.Needs) > 0, progressAt, now, progressAfter)
	}
	r.Summary = r.summarize(now)
}

// SetHostOffline corrects a complete report whose host was lost or came back since.
func (r *ControlSessionReport) SetHostOffline(offline bool, now time.Time) {
	if r.HostOffline != offline {
		r.HostOffline = offline
		r.Summary = r.summarize(now)
	}
}

func (r *ControlSessionReport) reportedPhase() string {
	if r.PhaseReported {
		return r.Phase
	}
	return ""
}

func ageSecondsVal(now, at time.Time) int64 {
	// The clock of a host can be ahead.
	return int64(max(0, now.Sub(at)) / time.Second)
}

func ageSeconds(now time.Time, at *time.Time) *int64 {
	if at == nil {
		return nil
	}
	return new(ageSecondsVal(now, *at))
}

// NoAnswer says that a session has waited for an answer since then, if that is at least after; nil otherwise and when after is 0.
func NoAnswer(since, now time.Time, after time.Duration) *ControlStuck {
	if after == 0 || now.Sub(since) < after {
		return nil
	}
	var buf [64]byte
	b := append(buf[:0], "Nobody has answered for "...)
	b = appendPlainAge(b, int(now.Sub(since)/time.Minute))
	b = append(b, '.')
	return &ControlStuck{Reason: StuckNoAnswer, Since: since, Text: string(b)}
}

// NoProgress says that a session has shown no progress since at, if it should have: nil when it has, when it is finished, failed or waits for somebody, when at is not known and when after is 0. phase is the one the session named, or empty.
func NoProgress(state, phase string, waits bool, at *time.Time, now time.Time, after time.Duration) *ControlStuck {
	if after == 0 || waits || at == nil || now.Sub(*at) < after {
		return nil
	}
	mins := int(now.Sub(*at) / time.Minute)
	switch state {
	case HookStateRunning, HookStateWaiting:
		var buf [64]byte
		b := append(buf[:0], "No progress update for "...)
		b = appendPlainAge(b, mins)
		b = append(b, '.')
		return &ControlStuck{Reason: StuckNoProgress, Since: *at, Text: string(b)}
	case HookStateDone, HookStateWaitingInput:
		if phase != "" && phase != PhaseDone {
			var buf [128]byte
			b := append(buf[:0], "Stopped "...)
			b = appendPlainAge(b, mins)
			b = append(b, " ago while "...)
			b = append(b, phase...)
			b = append(b, ", without saying that it is done."...)
			return &ControlStuck{Reason: StuckStopped, Since: *at, Text: string(b)}
		}
	}
	return nil
}

// PlainAge writes a time span as people say it, in minutes up to a day: under 1m, 12m, 3h 5m, 2d 4h.
func PlainAge(d time.Duration) string {
	m := int(d / time.Minute)
	if m < 1 {
		return "under 1m"
	}
	var buf [24]byte
	b := appendPlainAge(buf[:0], m)
	return string(b)
}

func appendPlainAge(dst []byte, m int) []byte {
	if m < 1 {
		return append(dst, "under 1m"...)
	}
	if m < 60 {
		dst = strconv.AppendInt(dst, int64(m), 10)
		return append(dst, 'm')
	}
	if m < 24*60 {
		dst = strconv.AppendInt(dst, int64(m/60), 10)
		dst = append(dst, 'h')
		if rem := m % 60; rem != 0 {
			dst = append(dst, ' ')
			dst = strconv.AppendInt(dst, int64(rem), 10)
			dst = append(dst, 'm')
		}
		return dst
	}
	h := m / 60
	dst = strconv.AppendInt(dst, int64(h/24), 10)
	dst = append(dst, 'd')
	if rem := h % 24; rem != 0 {
		dst = append(dst, ' ')
		dst = strconv.AppendInt(dst, int64(rem), 10)
		dst = append(dst, 'h')
	}
	return dst
}

// plainStates says a state in words.
var plainStates = map[string]string{
	HookStateRunning:      "Working",
	HookStateNeedsInput:   "Waiting for an answer",
	HookStateBlocked:      "Blocked",
	HookStateWaiting:      "Waiting",
	HookStateWaitingReset: "Waiting for the usage limit to reset",
	HookStateFailed:       "Failed",
	HookStateWaitingInput: "Waiting for a message or a decision",
	HookStateDone:         "Not working",
	HookStateClosed:       "Closed",
}

func (r *ControlSessionReport) summarize(now time.Time) string {
	var stack [256]byte
	b := stack[:0]
	switch {
	case r.State == HookStateDone && r.reportedPhase() == PhaseDone:
		b = append(b, "Done"...)
	default:
		b = append(b, cmp.Or(plainStates[r.State], r.State)...)
		switch {
		case r.State == HookStateWaiting && r.WaitingFor != "":
			b = append(b, " for "...)
			b = append(b, r.WaitingFor...)
		case r.State == HookStateFailed && r.Error != "":
			b = append(b, ": "...)
			b = append(b, oneLine(r.Error, maxEventError)...)
		}
	}
	if p := r.reportedPhase(); p != "" && p != PhaseDone && (p != PhaseBlocked || r.State != HookStateBlocked) {
		b = append(b, ", "...)
		b = append(b, p...)
	}
	if r.Steps > 0 || r.Percent != nil {
		b = append(b, ", "...)
		b = r.appendProgressText(b)
	}
	if r.Activity != "" && r.State != HookStateFailed {
		b = append(b, ": "...)
		b = append(b, strings.TrimRight(r.Activity, ".")...)
	}
	// Trim trailing '.' from head and terminate with '.'.
	for len(b) > 0 && b[len(b)-1] == '.' {
		b = b[:len(b)-1]
	}
	b = append(b, '.')
	for _, n := range r.Needs {
		b = append(b, " Needs "...)
		b = append(b, needWords(n.Kind)...)
		b = append(b, " for "...)
		b = appendPlainAge(b, int(now.Sub(n.Since)/time.Minute))
		b = append(b, ": "...)
		b = append(b, strings.TrimRight(n.Text, ".")...)
		b = append(b, '.')
	}
	for _, p := range r.PullRequests {
		b = append(b, " PR #"...)
		b = strconv.AppendInt(b, int64(p.Number), 10)
		if p.State != "" {
			b = append(b, " is "...)
			b = append(b, p.State...)
		}
		if p.State == "open" && p.Checks != "" && p.Checks != ChecksNone {
			b = append(b, ", checks "...)
			b = append(b, p.Checks...)
		}
		if p.State == "open" && p.Conflict {
			b = append(b, ", conflicts with its base branch"...)
		}
		if p.State == "open" && p.BehindBase {
			b = append(b, ", is behind its base branch"...)
		}
		b = append(b, '.')
	}
	if t := r.Tests; t != nil {
		b = append(b, " Tests: "...)
		b = t.appendPlain(b)
		for len(b) > 0 && b[len(b)-1] == '.' {
			b = b[:len(b)-1]
		}
		b = append(b, '.')
	}
	if r.Stuck != nil && r.Stuck.Reason != StuckNoAnswer {
		b = append(b, ' ')
		b = append(b, r.Stuck.Text...)
	}
	if r.HostOffline {
		b = append(b, " Its host is offline, so this is the last known state."...)
	}
	return string(b)
}

// needWords names a kind of need with its article.
func needWords(kind string) string {
	switch kind {
	case NeedApproval:
		return "an approval"
	case NeedDecision:
		return "a decision"
	}
	return kind
}

func (r *ControlSessionReport) appendProgressText(dst []byte) []byte {
	wrote := false
	if r.Steps > 0 {
		dst = append(dst, "step "...)
		dst = strconv.AppendInt(dst, int64(r.Step), 10)
		dst = append(dst, " of "...)
		dst = strconv.AppendInt(dst, int64(r.Steps), 10)
		wrote = true
	}
	if r.Percent != nil {
		if wrote {
			dst = append(dst, ", "...)
		}
		dst = strconv.AppendInt(dst, int64(*r.Percent), 10)
		dst = append(dst, '%')
	}
	return dst
}

// ProgressText is how far the session is, as in "step 3 of 8" or "40%"; empty when that is not known.
func (r *ControlSessionReport) ProgressText() string {
	if r.Steps <= 0 && r.Percent == nil {
		return ""
	}
	var buf [48]byte
	return string(r.appendProgressText(buf[:0]))
}

func (t SessionTestResults) appendPlain(dst []byte) []byte {
	if t.Passed <= 0 && t.Failed <= 0 && t.Skipped <= 0 {
		return append(dst, cmp.Or(t.Summary, "no counts given")...)
	}
	wrote := false
	add := func(n int, what string) {
		if n <= 0 {
			return
		}
		if wrote {
			dst = append(dst, ", "...)
		}
		dst = strconv.AppendInt(dst, int64(n), 10)
		dst = append(dst, ' ')
		dst = append(dst, what...)
		wrote = true
	}
	add(t.Passed, "passed")
	add(t.Failed, "failed")
	add(t.Skipped, "skipped")
	if t.Summary != "" {
		dst = append(dst, " ("...)
		dst = append(dst, t.Summary...)
		dst = append(dst, ')')
	}
	return dst
}

// Plain is t in words, as in "120 passed, 2 failed (go test ./...)".
func (t SessionTestResults) Plain() string {
	if t.Passed <= 0 && t.Failed <= 0 && t.Skipped <= 0 {
		return cmp.Or(t.Summary, "no counts given")
	}
	var buf [96]byte
	return string(t.appendPlain(buf[:0]))
}

// What the checks of a change request say.
const (
	ChecksPassing = "passing"
	ChecksFailed  = "failed"
	ChecksPending = "pending"
	ChecksNone    = "none"
)

// SortControlSessions puts the sessions that are stuck or wait for somebody first, then those at work, then the finished ones, each by host and title.
func SortControlSessions(list []ControlSessionReport) {
	rank := func(r *ControlSessionReport) int {
		switch {
		case r.Stuck != nil, StateAsks(r.State), r.State == HookStateFailed:
			return 0
		case len(r.Needs) > 0, r.State == HookStateWaitingInput:
			return 1
		case r.State == HookStateDone, r.State == HookStateClosed:
			return 3
		}
		return 2
	}
	slices.SortStableFunc(list, func(a, b ControlSessionReport) int {
		return cmp.Or(cmp.Compare(rank(&a), rank(&b)), cmp.Compare(a.HostName, b.HostName), cmp.Compare(a.Title, b.Title), cmp.Compare(a.SessionID, b.SessionID))
	})
}
