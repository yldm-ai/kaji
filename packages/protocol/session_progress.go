package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Progress of a session: what it says about its own work with the report_progress tool or kaji session progress, and what its to-do list shows meanwhile. The control center reads it for whoever manages the work.

const (
	// MsgSessionProgressReportReq changes what a session says about its progress.
	MsgSessionProgressReportReq  = "session.progress.report.request"
	MsgSessionProgressReportResp = "session.progress.report.response"
	// MsgSessionAutoAnswerReq has the daemon answer a session that waits for nothing but routine asks (RoutineAsk). It refuses every other session.
	MsgSessionAutoAnswerReq  = "session.auto_answer.request"
	MsgSessionAutoAnswerResp = "session.auto_answer.response"
)

// Phases of a session's work.
const (
	PhaseInvestigating = "investigating" // finds out what is to be done
	PhaseImplementing  = "implementing"  // makes the change
	PhaseTesting       = "testing"       // checks that it works
	PhaseWaiting       = "waiting"       // for something that ends by itself, such as CI or a review
	PhaseBlocked       = "blocked"       // cannot go on until somebody helps
	PhaseDone          = "done"          // everything asked for is finished
)

// SessionPhases lists the phases in the order that work goes through them.
var SessionPhases = []string{PhaseInvestigating, PhaseImplementing, PhaseTesting, PhaseWaiting, PhaseBlocked, PhaseDone}

// Kinds of what a session needs from somebody.
const (
	NeedInput       = "input"       // information that only a person has
	NeedApproval    = "approval"    // permission for something it may not do by itself
	NeedCredentials = "credentials" // an account, a key or a sign-in
	NeedDecision    = "decision"    // a choice between ways to go on
)

// SessionNeedKinds lists the kinds of needs.
var SessionNeedKinds = []string{NeedInput, NeedApproval, NeedCredentials, NeedDecision}

const (
	maxProgressLine = 200
	maxNeedText     = 500
	maxNeedCode     = 64
	maxNeeds        = 10
	maxSteps        = 10000
)

// SessionProgress is the last known progress of a session. It is replaced, never changed in place.
type SessionProgress struct {
	// Phase is one of SessionPhases; empty while the session has not named one, or since a new message ended a phase that waited or was done.
	Phase string `json:"phase,omitempty"`
	// Activity is what the session does at the moment, in one line.
	Activity string `json:"activity,omitempty"`
	// Percent is how much of the work is done, and Step of Steps the same in steps. Either is set only when the session knows it.
	Percent *int `json:"percent,omitempty"`
	Step    int  `json:"step,omitempty"`
	Steps   int  `json:"steps,omitempty"`
	// Needs is what the session needs from somebody, the oldest first.
	Needs []SessionNeed `json:"needs,omitempty"`
	// PullRequest is the URL of the change request the session opened.
	PullRequest string              `json:"pullRequest,omitempty"`
	Tests       *SessionTestResults `json:"tests,omitempty"`
	// ReportedAt is when the session last reported; nil when it never did and only Todo is known.
	ReportedAt *time.Time `json:"reportedAt,omitempty"`
	// Todo is the session's own to-do list, which the daemon follows without a report.
	Todo *SessionTodoProgress `json:"todo,omitempty"`
	// Recheck is set while the daemon has asked the session about a wait that nobody ended.
	Recheck *SessionRecheck `json:"recheck,omitempty"`
}

// SessionNeed is one thing a session needs from somebody.
type SessionNeed struct {
	// Kind is one of SessionNeedKinds.
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Since is when the session first asked for it.
	Since time.Time `json:"since"`
	// Routine says that it only asks whether to push, to open a pull request or to go on, which the standing policy answers. The session's daemon sets it.
	Routine bool `json:"routine,omitempty"`
	// Code is the code that somebody has to confirm outside of Kaji, such as the one of a device sign-in. It is read from Text when the session does not name it.
	Code string `json:"code,omitempty"`
}

// PendingCode is the code of an approval outside of Kaji that the session waits for, empty without one.
func (p *SessionProgress) PendingCode() string {
	if p != nil {
		for _, n := range p.Needs {
			if n.Code != "" {
				return n.Code
			}
		}
	}
	return ""
}

// SessionTestResults sums up the last test run a session told about.
type SessionTestResults struct {
	Passed  int `json:"passed,omitempty"`
	Failed  int `json:"failed,omitempty"`
	Skipped int `json:"skipped,omitempty"`
	// Summary says in one line what was run, or what fails.
	Summary string    `json:"summary,omitempty"`
	At      time.Time `json:"at"`
}

// SessionTodoProgress counts a session's to-do list.
type SessionTodoProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
	// Current is the item in progress.
	Current string `json:"current,omitempty"`
	// At is when the list last changed.
	At time.Time `json:"at"`
}

// SessionProgressReport changes the progress of a session. What is left out stays as it is, except that Activity is cleared by a new Phase, Percent and Step replace each other, and the phase done clears the needs.
type SessionProgressReport struct {
	SessionID string `json:"sessionId"`
	Phase     string `json:"phase,omitempty"`
	Activity  string `json:"activity,omitempty"`
	Percent   *int   `json:"percent,omitempty"`
	Step      int    `json:"step,omitempty"`
	Steps     int    `json:"steps,omitempty"`
	// Needs replaces the list; an empty one that is not nil clears it. A need that was there before keeps its age. Since is ignored.
	Needs       []SessionNeed `json:"needs,omitzero"`
	PullRequest string        `json:"pullRequest,omitempty"`
	// Tests replaces the last results. At is ignored.
	Tests *SessionTestResults `json:"tests,omitempty"`
}

// SessionProgressResponse is the session after a report.
type SessionProgressResponse struct {
	Session SessionSnapshot `json:"session"`
}

// SessionAutoAnswerRequest names the session to answer.
type SessionAutoAnswerRequest struct {
	SessionID string `json:"sessionId"`
}

// SessionAutoAnswerResponse is what the session was told.
type SessionAutoAnswerResponse struct {
	Answer string `json:"answer"`
}

// Apply returns p after the report r, made at now. p may be nil and is not changed.
func (p *SessionProgress) Apply(r SessionProgressReport, now time.Time) (*SessionProgress, error) {
	var next SessionProgress
	if p != nil {
		next = *p
	}
	// What Kaji wrote for a session that did not say what it needs follows its phase and activity.
	var unnamed *time.Time
	if next.Phase == PhaseBlocked && len(next.Needs) == 1 && next.Needs[0] == next.unnamedNeed(&next.Needs[0].Since) {
		unnamed, next.Needs = &next.Needs[0].Since, nil
	}
	r.Phase = strings.ToLower(strings.TrimSpace(r.Phase))
	r.Activity = oneLine(r.Activity, maxProgressLine)
	r.PullRequest = strings.TrimSpace(r.PullRequest)
	if r.Phase == "" && r.Activity == "" && r.Percent == nil && r.Step == 0 && r.Steps == 0 && r.Needs == nil && r.PullRequest == "" && r.Tests == nil {
		return nil, errors.New("the report says nothing; give at least a phase or an activity")
	}
	if r.Phase != "" {
		if !slices.Contains(SessionPhases, r.Phase) {
			return nil, fmt.Errorf("unknown phase %q (expected %s)", r.Phase, strings.Join(SessionPhases, ", "))
		}
		if r.Phase != next.Phase {
			next.Phase, next.Activity = r.Phase, ""
		}
	}
	if r.Activity != "" {
		next.Activity = r.Activity
	}
	if r.Percent != nil && (*r.Percent < 0 || *r.Percent > 100) {
		return nil, errors.New("percent must be between 0 and 100")
	}
	if r.Step < 0 || r.Steps < 0 || r.Step > r.Steps || r.Steps > maxSteps {
		return nil, fmt.Errorf("step must be between 0 and steps, and steps at most %d", maxSteps)
	}
	if r.Percent != nil || r.Steps > 0 {
		next.Percent, next.Step, next.Steps = nil, r.Step, r.Steps
		if r.Percent != nil {
			next.Percent = new(*r.Percent)
		}
	}
	if r.Phase == PhaseDone {
		if len(r.Needs) > 0 {
			return nil, errors.New("a session that is done needs nothing; use blocked or waiting")
		}
		next.Needs = nil
	}
	if r.Needs != nil {
		needs, err := mergeNeeds(next.Needs, r.Needs, now)
		if err != nil {
			return nil, err
		}
		next.Needs = needs
		if len(needs) > 0 && next.Phase == PhaseDone {
			// It was done, and what it needs now is news.
			next.Phase, next.Activity = "", r.Activity
		}
	}
	if next.Phase == PhaseBlocked && len(next.Needs) == 0 {
		if r.Needs != nil && r.Phase == "" {
			// As in Answered.
			next.Phase, next.Activity = "", r.Activity
		} else {
			next.Needs = []SessionNeed{next.unnamedNeed(cmp.Or(unnamed, &now))}
		}
	}
	if len(next.Needs) == 0 {
		next.Recheck = nil
	}
	if r.PullRequest != "" {
		ref, ok := ParseChangeRequestURL(r.PullRequest)
		if !ok {
			return nil, fmt.Errorf("%q is not the URL of a pull request", r.PullRequest)
		}
		next.PullRequest = ref.URL
	}
	if t := r.Tests; t != nil {
		if t.Passed < 0 || t.Failed < 0 || t.Skipped < 0 {
			return nil, errors.New("test counts must not be negative")
		}
		next.Tests = &SessionTestResults{Passed: t.Passed, Failed: t.Failed, Skipped: t.Skipped, Summary: oneLine(t.Summary, maxProgressLine), At: now}
	}
	next.ReportedAt = &now
	return &next, nil
}

// unnamedNeed is the need of a session that says only that it is blocked. The needs decide whether a session counts as blocked, so without one it would count as done.
func (p *SessionProgress) unnamedNeed(since *time.Time) SessionNeed {
	return SessionNeed{Kind: NeedInput, Text: cmp.Or(oneLine(p.Activity, maxNeedText), "It says that it cannot go on, but not what it needs."), Since: *since}
}

func mergeNeeds(last, given []SessionNeed, now time.Time) ([]SessionNeed, error) {
	if len(given) > maxNeeds {
		return nil, fmt.Errorf("at most %d needs can be reported", maxNeeds)
	}
	var out []SessionNeed
	for _, n := range given {
		n.Kind, n.Text, n.Since = strings.ToLower(strings.TrimSpace(n.Kind)), oneLine(n.Text, maxNeedText), now
		if !slices.Contains(SessionNeedKinds, n.Kind) {
			return nil, fmt.Errorf("unknown need %q (expected %s)", n.Kind, strings.Join(SessionNeedKinds, ", "))
		}
		if n.Text == "" {
			return nil, fmt.Errorf("say in text what the %s is about", n.Kind)
		}
		if n.Code = oneLine(n.Code, maxNeedCode); n.Code == "" {
			n.Code = ApprovalCode(n.Text)
		}
		n.Routine = n.Kind != NeedCredentials && n.Code == "" && RoutineAsk(n.Text)
		// Another code is another request, which somebody has to hear of.
		same := func(o SessionNeed) bool { return o.Kind == n.Kind && o.Text == n.Text && o.Code == n.Code }
		if i := slices.IndexFunc(last, same); i >= 0 {
			n.Since = last[i].Since
		}
		if !slices.ContainsFunc(out, same) {
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, func(a, b SessionNeed) int { return a.Since.Compare(b.Since) })
	return out, nil
}

// Asked returns p with what the session asked at the end of its reply, as if it had reported that itself.
func (p *SessionProgress) Asked(ask string, routine bool, now time.Time) *SessionProgress {
	var next SessionProgress
	if p != nil {
		next = *p
	}
	need := SessionNeed{Kind: NeedDecision, Text: ask, Since: now, Routine: routine}
	if routine {
		need.Kind = NeedApproval
	}
	if next.Phase == PhaseDone {
		// It says that it is done and still asks whether to push: it is not.
		next.Phase, next.Activity = "", ""
	}
	// The question stands at the end.
	if r := []rune(ask); len(r) > maxNeedText {
		need.Text = "…" + string(r[len(r)-maxNeedText+1:])
	}
	next.Needs = []SessionNeed{need}
	return &next
}

// AwaitsApproval returns p with the approval outside of Kaji that the session asked for at the end of its reply, as if it had reported that itself.
func (p *SessionProgress) AwaitsApproval(ask, code string, now time.Time) *SessionProgress {
	next := *p.Asked(ask, false, now)
	next.Needs[0].Kind, next.Needs[0].Code = NeedApproval, code
	return &next
}

// Answered returns p after somebody answered what the session needs of the given kinds, or all of it when none is given, while its turn goes on. A session that needs nothing more is no longer blocked.
func (p *SessionProgress) Answered(kinds ...string) *SessionProgress {
	return p.withoutNeeds(func(n SessionNeed) bool { return len(kinds) == 0 || slices.Contains(kinds, n.Kind) })
}

func (p *SessionProgress) withoutNeeds(over func(SessionNeed) bool) *SessionProgress {
	if p.NeedsSince() == nil {
		return p
	}
	left := slices.DeleteFunc(slices.Clone(p.Needs), over)
	if len(left) == len(p.Needs) {
		return p
	}
	next := *p
	next.Needs = left
	if len(left) == 0 {
		next.Needs, next.Recheck = nil, nil
		if next.Phase == PhaseBlocked {
			next.Phase, next.Activity = "", ""
		}
	}
	if next.isEmpty() {
		return nil
	}
	return &next
}

// Resumed returns p after a message started or reached a turn: what the session waited for has happened, and one that was done has new work. With answered the message is from a person or another session, which also answers what the session needed.
func (p *SessionProgress) Resumed(answered bool) *SessionProgress {
	if p == nil {
		return nil
	}
	next := *p
	if answered {
		next.Needs, next.Recheck = nil, nil
	}
	switch {
	case next.Phase == PhaseDone:
		next.Percent, next.Step, next.Steps, next.Tests = nil, 0, 0, nil
		fallthrough
	case next.Phase == PhaseWaiting, next.Phase == PhaseBlocked && answered:
		next.Phase, next.Activity = "", ""
	}
	if t := next.Todo; t != nil && t.Done == t.Total {
		next.Todo = nil
	}
	if next.isEmpty() {
		return nil
	}
	return &next
}

func (p *SessionProgress) isEmpty() bool {
	if p == nil {
		return true
	}
	return p.Phase == "" &&
		p.Activity == "" &&
		p.Percent == nil &&
		p.Step == 0 &&
		p.Steps == 0 &&
		p.Needs == nil &&
		p.PullRequest == "" &&
		p.Tests == nil &&
		p.Todo == nil &&
		p.Recheck == nil
}

// WithTodos returns p with the state of the session's to-do list, and whether that is news. An empty list takes it away.
func (p *SessionProgress) WithTodos(todos []TodoItem, now time.Time) (*SessionProgress, bool) {
	var next SessionProgress
	if p != nil {
		next = *p
	}
	last := next.Todo
	if len(todos) == 0 {
		if last == nil {
			return p, false
		}
		next.Todo = nil
		return &next, true
	}
	t := SessionTodoProgress{Total: len(todos), At: now}
	for _, item := range todos {
		switch item.Status {
		case "completed":
			t.Done++
		case "in_progress":
			if t.Current == "" {
				t.Current = oneLine(item.Content, maxProgressLine)
			}
		}
	}
	if last != nil && last.Done == t.Done && last.Total == t.Total && last.Current == t.Current {
		return p, false
	}
	next.Todo = &t
	return &next, true
}

// Equal reports whether p and o say the same.
func (p *SessionProgress) Equal(o *SessionProgress) bool {
	if p == o {
		return true
	}
	if p == nil || o == nil {
		return false
	}
	if p.Phase != o.Phase ||
		p.Activity != o.Activity ||
		p.Step != o.Step ||
		p.Steps != o.Steps ||
		p.PullRequest != o.PullRequest {
		return false
	}
	if (p.Percent == nil) != (o.Percent == nil) || (p.Percent != nil && *p.Percent != *o.Percent) {
		return false
	}
	if (p.ReportedAt == nil) != (o.ReportedAt == nil) || (p.ReportedAt != nil && *p.ReportedAt != *o.ReportedAt) {
		return false
	}
	if (p.Tests == nil) != (o.Tests == nil) || (p.Tests != nil && *p.Tests != *o.Tests) {
		return false
	}
	if (p.Todo == nil) != (o.Todo == nil) || (p.Todo != nil && *p.Todo != *o.Todo) {
		return false
	}
	if (p.Recheck == nil) != (o.Recheck == nil) || (p.Recheck != nil && *p.Recheck != *o.Recheck) {
		return false
	}
	if len(p.Needs) != len(o.Needs) || (p.Needs == nil) != (o.Needs == nil) {
		return false
	}
	for i := range p.Needs {
		if p.Needs[i] != o.Needs[i] {
			return false
		}
	}
	return true
}

// UpdatedAt is when p last changed by a report or by the to-do list; zero when p is nil.
func (p *SessionProgress) UpdatedAt() time.Time {
	var at time.Time
	if p == nil {
		return at
	}
	if p.ReportedAt != nil {
		at = *p.ReportedAt
	}
	if p.Todo != nil && p.Todo.At.After(at) {
		at = p.Todo.At
	}
	return at
}

// NeedsSince is when the oldest need was reported, nil without one.
func (p *SessionProgress) NeedsSince() *time.Time {
	if p == nil || len(p.Needs) == 0 {
		return nil
	}
	return new(p.Needs[0].Since)
}

// Now is what the session does and how far it is, whichever of its report and its to-do list is newer. Percent and steps come from the same one of the two.
func (p *SessionProgress) Now() (activity string, percent *int, step, steps int) {
	if p == nil {
		return "", nil, 0, 0
	}
	activity, percent, step, steps = p.Activity, p.Percent, p.Step, p.Steps
	t := p.Todo
	if t == nil {
		return activity, percent, step, steps
	}
	newer := p.ReportedAt == nil || t.At.After(*p.ReportedAt)
	if t.Current != "" && (newer || activity == "") {
		activity = t.Current
	}
	if newer || percent == nil && steps == 0 {
		percent, step, steps = nil, t.Done, t.Total
	}
	return activity, percent, step, steps
}

// oneLine puts text on one line of at most limit characters.
func oneLine(text string, limit int) string {
	return collapseLine(text, limit, false, false)
}

// collapseLine collapses runs of whitespace (and control characters when dropControl is set)
// into single ASCII spaces, trims leading/trailing runs, and truncates to at most limit runes
// with a trailing ellipsis. Clean strings within limit return text with zero allocations.
func collapseLine(text string, limit int, dropControl, dropInvalidUTF8 bool) string {
	if text == "" {
		return ""
	}
	// Fast path: check if text is already clean and within limit runes.
	clean := true
	runes := 0
	prevSpace := true // reject leading space
	for i := 0; i < len(text); {
		b := text[i]
		if b < utf8.RuneSelf {
			if b == ' ' {
				if prevSpace {
					clean = false
					break
				}
				prevSpace = true
			} else if b <= 0x20 || (dropControl && b == 0x7f) {
				clean = false
				break
			} else {
				prevSpace = false
			}
			runes++
			if runes > limit {
				clean = false
				break
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && size == 1 && dropInvalidUTF8 {
			clean = false
			break
		}
		if unicode.IsSpace(r) || (dropControl && unicode.IsControl(r)) {
			clean = false
			break
		}
		prevSpace = false
		runes++
		if runes > limit {
			clean = false
			break
		}
		i += size
	}
	if clean && !prevSpace {
		return text
	}

	// Single-pass builder path.
	capHint := len(text)
	if maxHint := limit * 4; capHint > maxHint && maxHint > 0 {
		capHint = maxHint
	}
	buf := make([]byte, 0, capHint+4)
	outRunes := 0
	cutLen := 0
	pendingSpace := false
	hasWord := false
	for i := 0; i < len(text); {
		var r rune
		var size int
		b := text[i]
		if b < utf8.RuneSelf {
			r, size = rune(b), 1
			if b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r' || (dropControl && (b < 0x20 || b == 0x7f)) {
				if hasWord {
					pendingSpace = true
				}
				i++
				continue
			}
		} else {
			r, size = utf8.DecodeRuneInString(text[i:])
			if r == utf8.RuneError && size == 1 && dropInvalidUTF8 {
				i++
				continue
			}
			if unicode.IsSpace(r) || (dropControl && unicode.IsControl(r)) {
				if hasWord {
					pendingSpace = true
				}
				i += size
				continue
			}
		}
		if pendingSpace {
			if outRunes == limit {
				// Overflow: truncating at cutLen (limit-1 runes).
				buf = buf[:cutLen]
				if len(buf) > 0 && buf[len(buf)-1] == ' ' {
					buf = buf[:len(buf)-1]
				}
				buf = append(buf, "…"...)
				return string(buf)
			}
			buf = append(buf, ' ')
			outRunes++
			if outRunes == limit-1 {
				cutLen = len(buf)
			}
			pendingSpace = false
		}
		if outRunes == limit {
			buf = buf[:cutLen]
			if len(buf) > 0 && buf[len(buf)-1] == ' ' {
				buf = buf[:len(buf)-1]
			}
			buf = append(buf, "…"...)
			return string(buf)
		}
		if b < utf8.RuneSelf {
			buf = append(buf, b)
		} else {
			buf = utf8.AppendRune(buf, r)
		}
		outRunes++
		if outRunes == limit-1 {
			cutLen = len(buf)
		}
		hasWord = true
		i += size
	}
	return string(buf)
}
