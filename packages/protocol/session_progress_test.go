package protocol

import (
	"strings"
	"testing"
	"time"
)

func applied(t *testing.T, p *SessionProgress, r SessionProgressReport, at time.Time) *SessionProgress {
	t.Helper()
	next, err := p.Apply(r, at)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestSessionProgressApply(t *testing.T) {
	start := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	p := applied(t, nil, SessionProgressReport{Phase: " Implementing ", Activity: "Writing\n the watcher", Step: 2, Steps: 5, Needs: []SessionNeed{{Kind: NeedApproval, Text: "push to main"}}}, start)
	if p.Phase != PhaseImplementing || p.Activity != "Writing the watcher" || p.Step != 2 || p.Steps != 5 || len(p.Needs) != 1 || !p.Needs[0].Since.Equal(start) || !p.ReportedAt.Equal(start) {
		t.Fatalf("first report = %+v", p)
	}

	// What is left out stays, a need keeps its age, and percent takes the place of the steps.
	later, forty := start.Add(time.Hour), 40
	next := applied(t, p, SessionProgressReport{Percent: &forty, Needs: []SessionNeed{{Kind: NeedDecision, Text: "A or B"}, {Kind: NeedApproval, Text: "push to main"}}}, later)
	if next.Phase != PhaseImplementing || next.Activity == "" || next.Steps != 0 || *next.Percent != 40 {
		t.Errorf("second report = %+v", next)
	}
	if len(next.Needs) != 2 || !next.Needs[0].Since.Equal(start) || !next.Needs[1].Since.Equal(later) || !next.NeedsSince().Equal(start) {
		t.Errorf("needs = %+v", next.Needs)
	}
	if p.Percent != nil || len(p.Needs) != 1 {
		t.Errorf("the last progress was changed: %+v", p)
	}

	if got := applied(t, next, SessionProgressReport{Phase: PhaseTesting}, later); got.Activity != "" || len(got.Needs) != 2 {
		t.Errorf("a new phase keeps the old activity or loses the needs: %+v", got)
	}
	if got := applied(t, next, SessionProgressReport{Needs: []SessionNeed{}}, later); got.Needs != nil {
		t.Errorf("needs after an empty list = %+v", got.Needs)
	}
	done := applied(t, next, SessionProgressReport{Phase: PhaseDone, PullRequest: "https://github.com/Acme/widgets/pull/12/files", Tests: &SessionTestResults{Passed: 3}}, later)
	if done.Needs != nil || done.PullRequest != "https://github.com/acme/widgets/pull/12" || done.Tests.Passed != 3 || !done.Tests.At.Equal(later) {
		t.Errorf("done = %+v", done)
	}

	over := 101
	for name, r := range map[string]SessionProgressReport{
		"nothing":        {},
		"phase":          {Phase: "almost"},
		"percent":        {Percent: &over},
		"step":           {Step: 3, Steps: 2},
		"kind":           {Needs: []SessionNeed{{Kind: "money", Text: "x"}}},
		"empty need":     {Needs: []SessionNeed{{Kind: NeedInput, Text: "  "}}},
		"done and needs": {Phase: PhaseDone, Needs: []SessionNeed{{Kind: NeedInput, Text: "x"}}},
		"pull request":   {PullRequest: "https://example.com/12"},
		"tests":          {Tests: &SessionTestResults{Failed: -1}},
	} {
		if got, err := p.Apply(r, later); err == nil {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}
	long := applied(t, nil, SessionProgressReport{Activity: strings.Repeat("ü", 500)}, start)
	if n := len([]rune(long.Activity)); n != maxProgressLine {
		t.Errorf("the activity has %d characters", n)
	}
}

func TestSessionProgressAnswered(t *testing.T) {
	now := time.Now().UTC()
	p := applied(t, nil, SessionProgressReport{Phase: PhaseBlocked, Activity: "No key", Needs: []SessionNeed{{Kind: NeedApproval, Text: "push"}, {Kind: NeedCredentials, Text: "a key"}}}, now)
	if got := p.Answered(NeedApproval); got.Phase != PhaseBlocked || len(got.Needs) != 1 || got.Needs[0].Kind != NeedCredentials || len(p.Needs) != 2 {
		t.Errorf("one of two answered = %+v, before %+v", got, p)
	}
	if got := p.Answered(NeedInput); got != p {
		t.Errorf("another kind answered = %+v", got)
	}
	if got := p.Answered(); got != nil {
		t.Errorf("all answered = %+v", got)
	}
	works := applied(t, nil, SessionProgressReport{Phase: PhaseTesting, Activity: "Compiling", Needs: []SessionNeed{{Kind: NeedApproval, Text: "push"}}}, now)
	if got := works.Answered(NeedApproval); got.Phase != PhaseTesting || got.Activity != "Compiling" || got.Needs != nil {
		t.Errorf("answered while it works = %+v", got)
	}
	if got := (*SessionProgress)(nil).Answered(); got != nil {
		t.Errorf("nothing answered = %+v", got)
	}
}

func TestSessionProgressResumed(t *testing.T) {
	now := time.Now().UTC()
	blocked := applied(t, nil, SessionProgressReport{Phase: PhaseBlocked, Activity: "No key", Step: 1, Steps: 3, Needs: []SessionNeed{{Kind: NeedCredentials, Text: "a key"}}}, now)
	if got := blocked.Resumed(true); got.Phase != "" || got.Needs != nil || got.Activity != "" || got.Steps != 3 {
		t.Errorf("answered = %+v", got)
	}
	if got := blocked.Resumed(false); got.Phase != PhaseBlocked || len(got.Needs) != 1 {
		t.Errorf("a notification answered a need: %+v", got)
	}
	done := applied(t, nil, SessionProgressReport{Phase: PhaseDone, Tests: &SessionTestResults{Passed: 1}}, now)
	if got := done.Resumed(true); got != nil {
		t.Errorf("new work starts with %+v", got)
	}
	if got := applied(t, nil, SessionProgressReport{Phase: PhaseTesting}, now).Resumed(true); got.Phase != PhaseTesting {
		t.Errorf("a message in the middle of the work changed the phase to %q", got.Phase)
	}
}

func TestSessionProgressFollowsTheNewerOfReportAndTodos(t *testing.T) {
	start := time.Now().UTC()
	todos := []TodoItem{{Content: "Read", Status: "completed"}, {Content: "Write the test", Status: "in_progress"}, {Content: "Ship", Status: "pending"}}
	p, changed := (*SessionProgress)(nil).WithTodos(todos, start)
	if activity, _, step, steps := p.Now(); !changed || activity != "Write the test" || step != 1 || steps != 3 {
		t.Fatalf("progress = %+v", p)
	}
	if _, changed := p.WithTodos(todos, start.Add(time.Minute)); changed {
		t.Error("the same list is news")
	}
	fifty := 50
	p = applied(t, p, SessionProgressReport{Activity: "Fixing the build", Percent: &fifty}, start.Add(time.Minute))
	if activity, percent, _, steps := p.Now(); activity != "Fixing the build" || percent == nil || steps != 0 {
		t.Errorf("the older list wins: %q %v %d", activity, percent, steps)
	}
	todos[1].Status, todos[2].Status = "completed", "in_progress"
	p, _ = p.WithTodos(todos, start.Add(2*time.Minute))
	if activity, percent, step, _ := p.Now(); activity != "Ship" || percent != nil || step != 2 {
		t.Errorf("the older report wins: %q %v %d", activity, percent, step)
	}
}

// A session that only says that it is blocked was listed as done, and nobody heard of it.
func TestABlockedSessionAlwaysHasANeed(t *testing.T) {
	start := time.Now().UTC()
	later := start.Add(time.Minute)
	stopped := func(p *SessionProgress) string {
		return SessionHookState(SessionSnapshot{Status: SessionStatusIdle, LastUserText: "x", Progress: p})
	}
	p := applied(t, nil, SessionProgressReport{Phase: PhaseBlocked}, start)
	if len(p.Needs) != 1 || p.Needs[0].Text == "" || stopped(p) != HookStateBlocked {
		t.Fatalf("blocked without a word is %q with %+v", stopped(p), p.Needs)
	}
	p = applied(t, p, SessionProgressReport{Activity: "No key for staging"}, later)
	if len(p.Needs) != 1 || p.Needs[0].Text != "No key for staging" || !p.Needs[0].Since.Equal(start) {
		t.Errorf("the need does not follow the activity: %+v", p.Needs)
	}
	if got := applied(t, p, SessionProgressReport{Phase: PhaseTesting}, later); len(got.Needs) != 0 || stopped(got) == HookStateBlocked {
		t.Errorf("it goes on and still needs %+v", got.Needs)
	}
	if got := applied(t, p, SessionProgressReport{Needs: []SessionNeed{}}, later); got.Phase != "" || len(got.Needs) != 0 || stopped(got) == HookStateBlocked {
		t.Errorf("it needs nothing any more, and is %q with %+v", got.Phase, got.Needs)
	}
	if got := p.Resumed(true); got != nil && (got.Phase != "" || len(got.Needs) != 0) {
		t.Errorf("after an answer: %+v", got)
	}
	got := applied(t, p, SessionProgressReport{Needs: []SessionNeed{{Kind: NeedCredentials, Text: "a key"}}}, later)
	if len(got.Needs) != 1 || got.Needs[0].Kind != NeedCredentials {
		t.Errorf("a named need does not take its place: %+v", got.Needs)
	}
	if got = applied(t, got, SessionProgressReport{Phase: PhaseTesting}, later); len(got.Needs) != 1 {
		t.Errorf("a named need is gone with the phase: %+v", got.Needs)
	}
}

func TestSessionThatStoppedWithNeedsIsBlocked(t *testing.T) {
	since := time.Now().Add(-time.Hour).UTC()
	a := SessionSnapshot{Status: SessionStatusIdle, Progress: &SessionProgress{Phase: PhaseBlocked, Needs: []SessionNeed{{Kind: NeedInput, Text: "x", Since: since}}}}
	if s := SessionHookState(a); s != HookStateBlocked || !SessionHookNeedsInputSince(a).Equal(since) {
		t.Errorf("idle with a need is %q", s)
	}
	a.Status = SessionStatusRunning
	if s := SessionHookState(a); s != HookStateRunning || SessionHookNeedsInputSince(a) != nil {
		t.Errorf("a running session with a need is %q", s)
	}
	a.Status = SessionStatusClosed
	if s := SessionHookState(a); s != HookStateClosed {
		t.Errorf("a closed session is %q", s)
	}
}

func TestControlSessionReportSaysItPlainly(t *testing.T) {
	now := time.Now().UTC()
	ago := func(d time.Duration) *time.Time { return new(now.Add(-d)) }
	complete := func(r ControlSessionReport) ControlSessionReport {
		r.Complete(now, r.ProgressAt, 10*time.Minute, 30*time.Minute)
		return r
	}
	for _, c := range []struct {
		name, want, stuck string
		r                 ControlSessionReport
	}{
		{"working", "Working, implementing, step 3 of 8: Wiring the watcher. PR #739 is open, checks failed. Tests: 120 passed, 2 failed (go test ./...).", "",
			ControlSessionReport{State: HookStateRunning, Phase: PhaseImplementing, PhaseReported: true, Step: 3, Steps: 8, Activity: "Wiring the watcher.", ProgressAt: ago(time.Minute),
				PullRequests: []ControlSessionPullRequest{{Number: 739, State: "open", Checks: ChecksFailed}}, Tests: &SessionTestResults{Passed: 120, Failed: 2, Summary: "go test ./..."}}},
		{"needs", "Waiting for an answer, blocked. Needs credentials for 12m: a staging key.", StuckNoAnswer,
			ControlSessionReport{State: HookStateNeedsInput, Phase: PhaseBlocked, PhaseReported: true, ProgressAt: ago(time.Hour), Needs: []ControlNeed{{SessionNeed: SessionNeed{Kind: NeedCredentials, Text: "a staging key", Since: *ago(12 * time.Minute)}}}}},
		{"silent", "Working. No progress update for 42m.", StuckNoProgress, ControlSessionReport{State: HookStateRunning, Phase: PhaseTesting, ProgressAt: ago(42 * time.Minute)}},
		{"stopped", "Not working, testing. Stopped 3h 5m ago while testing, without saying that it is done.", StuckStopped, ControlSessionReport{State: HookStateDone, Phase: PhaseTesting, PhaseReported: true, ProgressAt: ago(185 * time.Minute)}},
		{"done", "Done.", "", ControlSessionReport{State: HookStateDone, Phase: PhaseDone, PhaseReported: true, ProgressAt: ago(50 * time.Hour)}},
		{"never reported", "Not working.", "", ControlSessionReport{State: HookStateDone, ProgressAt: ago(50 * time.Hour)}},
		{"old host", "Working.", "", ControlSessionReport{State: HookStateRunning}},
		{"limit", "Waiting for the usage limit to reset.", "", ControlSessionReport{State: HookStateWaitingReset, ProgressAt: ago(5 * time.Hour)}},
	} {
		r := complete(c.r)
		got := ""
		if r.Stuck != nil {
			got = r.Stuck.Reason
		}
		if r.Summary != c.want || got != c.stuck {
			t.Errorf("%s: %q, stuck %q\nwant %q, %q", c.name, r.Summary, got, c.want, c.stuck)
		}
	}
	for d, want := range map[time.Duration]string{time.Second: "under 1m", 59 * time.Minute: "59m", 3 * time.Hour: "3h", 52 * time.Hour: "2d 4h", 48 * time.Hour: "2d"} {
		if got := PlainAge(d); got != want {
			t.Errorf("PlainAge(%s) = %q, want %q", d, got, want)
		}
	}
}
