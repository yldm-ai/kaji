package protocol

import (
	"strings"
	"testing"
	"time"
)

func TestSessionHookState(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	for want, a := range map[string]SessionSnapshot{
		HookStateRunning:      {Status: SessionStatusRunning},
		HookStateNeedsInput:   {Status: SessionStatusRunning, PendingQuestions: []SessionQuestionRequest{{ID: "q"}}},
		HookStateWaiting:      {Status: SessionStatusIdle, WaitingOn: &SessionWaitingOn{Lock: "build"}},
		HookStateWaitingReset: {Status: SessionStatusError, UsageLimit: &SessionUsageLimit{ResetAt: &reset, AutoResume: true, Mode: UsageResumeContinue}},
		HookStateFailed:       {Status: SessionStatusError},
		HookStateWaitingInput: {Status: SessionStatusIdle},
		// An unread finish is done too: what the user has read does not matter.
		HookStateDone:     {Status: SessionStatusIdle, LastSequence: 1, AttentionRequired: true, AttentionReason: AttentionFinished},
		HookStateClosed:   {Status: SessionStatusClosed},
		HookStateArchived: {Status: SessionStatusIdle, Archived: true},
	} {
		if got := SessionHookState(a); got != want {
			t.Errorf("state = %s, want %s", got, want)
		}
	}
}

// What still needs someone or something is never called done, so it is neither left out of the counts nor archived.
func TestSessionHookStateBetweenTurns(t *testing.T) {
	asks := func(phase string, more ...func(*SessionSnapshot)) func(*SessionSnapshot) {
		return func(a *SessionSnapshot) {
			now := time.Now()
			a.Progress = &SessionProgress{Phase: phase, ReportedAt: &now, Needs: []SessionNeed{{Kind: NeedApproval, Text: "Start CI", Since: now}}}
			for _, m := range more {
				m(a)
			}
		}
	}
	command := func(a *SessionSnapshot) { a.BackgroundWork = []BackgroundWorkItem{{ID: "b", Kind: "shell"}} }
	for name, tc := range map[string]struct {
		change func(*SessionSnapshot)
		want   string
	}{
		"finished":            {func(*SessionSnapshot) {}, HookStateDone},
		"never got a message": {func(a *SessionSnapshot) { a.LastSequence = 0 }, HookStateWaitingInput},
		"bot home without a message": {func(a *SessionSnapshot) {
			a.LastSequence = 0
			a.Labels = map[string]string{"kaji.bot_handle": "kaji", "kaji.bot_role": "home"}
		}, HookStateDone},
		"bot group without a message": {func(a *SessionSnapshot) {
			a.LastSequence = 0
			a.Labels = map[string]string{"kaji.bot_role": "group"}
		}, HookStateDone},
		"bot home with pending question": {func(a *SessionSnapshot) {
			a.LastSequence = 0
			a.Labels = map[string]string{"kaji.bot_handle": "kaji", "kaji.bot_role": "home"}
			a.PendingQuestions = []SessionQuestionRequest{{ID: "q1"}}
		}, HookStateNeedsInput},
		"bot home with queued message": {func(a *SessionSnapshot) {
			a.LastSequence = 0
			a.Labels = map[string]string{"kaji.bot_handle": "kaji", "kaji.bot_role": "home"}
			a.QueuedMessages = make([]QueuedMessage, 1)
		}, HookStateWaitingInput},
		"closed without a message":                  {func(a *SessionSnapshot) { a.LastSequence, a.Status = 0, SessionStatusClosed }, HookStateClosed},
		"paused goal":                               {func(a *SessionSnapshot) { a.Goal = &SessionGoal{Status: GoalPaused} }, HookStateWaitingInput},
		"blocked goal":                              {func(a *SessionSnapshot) { a.Goal = &SessionGoal{Status: GoalBlocked} }, HookStateWaitingInput},
		"goal at its budget":                        {func(a *SessionSnapshot) { a.Goal = &SessionGoal{Status: GoalBudgetLimited} }, HookStateWaitingInput},
		"proposed move":                             {func(a *SessionSnapshot) { a.MoveProposal = &SessionMoveProposal{} }, HookStateWaitingInput},
		"proposed rule":                             {func(a *SessionSnapshot) { a.RuleProposals = make([]RuleProposal, 1) }, HookStateWaitingInput},
		"proposed skill":                            {func(a *SessionSnapshot) { a.SkillProposal = &SkillProposal{} }, HookStateWaitingInput},
		"rule of a closed session":                  {func(a *SessionSnapshot) { a.RuleProposals, a.Status = make([]RuleProposal, 1), SessionStatusClosed }, HookStateWaitingInput},
		"cut off by a restart":                      {func(a *SessionSnapshot) { a.LastError = "interrupted" }, HookStateWaitingInput},
		"stopped at its limit":                      {func(a *SessionSnapshot) { a.Limits = &SessionLimits{Stop: &TurnLimit{}} }, HookStateWaitingInput},
		"queue that does not start":                 {func(a *SessionSnapshot) { a.QueuedMessages = make([]QueuedMessage, 1) }, HookStateWaitingInput},
		"asks and is blocked":                       {asks(PhaseBlocked), HookStateBlocked},
		"asks after its report":                     {asks(PhaseWaiting), HookStateBlocked},
		"asks in a turn":                            {asks(PhaseBlocked, func(a *SessionSnapshot) { a.Status = SessionStatusRunning }), HookStateRunning},
		"asks while tests run":                      {asks(PhaseTesting, command), HookStateWaiting},
		"blocked beside a server":                   {asks(PhaseBlocked, command), HookStateBlocked},
		"finished beside a command":                 {command, HookStateWaiting},
		"finished beside a heartbeat":               {func(a *SessionSnapshot) { a.BackgroundWork = []BackgroundWorkItem{{ID: "h", Idle: true}} }, HookStateDone},
		"closed beside a command":                   {func(a *SessionSnapshot) { command(a); a.Status = SessionStatusClosed }, HookStateClosed},
		"blocked by a code while the sign-in waits": {asks(PhaseBlocked, command, func(a *SessionSnapshot) { a.Progress.Needs[0].Code = "AAAA-1111" }), HookStateWaiting},
		"blocked by a code and nothing waits":       {asks(PhaseBlocked, func(a *SessionSnapshot) { a.Progress.Needs[0].Code = "AAAA-1111" }), HookStateBlocked},
		"shows a code at the end while the sign-in waits": {func(a *SessionSnapshot) {
			command(a)
			a.Progress = a.Progress.AwaitsApproval("Enter the code AAAA-1111", "AAAA-1111", time.Now())
		}, HookStateWaiting},
		"question open beside a command": {func(a *SessionSnapshot) { command(a); a.PendingQuestions = []SessionQuestionRequest{{ID: "q1"}} }, HookStateNeedsInput},
		"asks beside a heartbeat":        {asks(PhaseTesting, func(a *SessionSnapshot) { a.BackgroundWork = []BackgroundWorkItem{{ID: "h", Idle: true}} }), HookStateBlocked},
		"asks while a subagent works":    {asks(PhaseBlocked, func(a *SessionSnapshot) { a.ProviderSubagents = []ProviderSubagent{{Status: ProviderSubagentRunning}} }), HookStateWaiting},
		"ends with a question while tests run": {asks(PhaseTesting, command, func(a *SessionSnapshot) {
			a.Progress = a.Progress.Asked("Which one?", false, time.Now().Add(time.Second))
		}), HookStateBlocked},
		"asks to push while tests run": {asks(PhaseTesting, command, func(a *SessionSnapshot) { a.Progress.Needs[0].Routine = true }), HookStateBlocked},
		"left-over attention in a turn": {func(a *SessionSnapshot) {
			a.Status, a.AttentionRequired, a.AttentionReason = SessionStatusRunning, true, "permission:Bash"
		}, HookStateRunning},
		"later message":          {func(a *SessionSnapshot) { a.LaterMessages = make([]LaterMessage, 1) }, HookStateWaiting},
		"later message, no turn": {func(a *SessionSnapshot) { a.LaterMessages, a.LastSequence = make([]LaterMessage, 1), 0 }, HookStateWaiting},
	} {
		a := SessionSnapshot{Status: SessionStatusIdle, LastSequence: 3}
		tc.change(&a)
		got := SessionHookState(a)
		if got != tc.want {
			t.Errorf("%s: state = %s, want %s", name, got, tc.want)
		}
		if finished := tc.want == HookStateDone || tc.want == HookStateClosed; SessionStateFinished(got) != finished {
			t.Errorf("%s: finished = %v", name, !finished)
		}
	}
}

func TestSessionOver(t *testing.T) {
	at := time.Now()
	failed := func(change func(*SessionSnapshot)) SessionSnapshot {
		a := SessionSnapshot{Status: SessionStatusError, LastError: "no credit", LastSequence: 3}
		change(&a)
		return a
	}
	for name, tc := range map[string]struct {
		a    SessionSnapshot
		over bool
	}{
		"done":                         {SessionSnapshot{Status: SessionStatusIdle, LastSequence: 3}, true},
		"done beside a command":        {SessionSnapshot{Status: SessionStatusIdle, LastSequence: 3, BackgroundWork: []BackgroundWorkItem{{ID: "b"}}}, true},
		"closed":                       {SessionSnapshot{Status: SessionStatusClosed, LastSequence: 3}, true},
		"without a message":            {SessionSnapshot{Status: SessionStatusIdle}, false},
		"failed":                       {failed(func(*SessionSnapshot) {}), true},
		"failed, without a message":    {failed(func(a *SessionSnapshot) { a.LastSequence = 0 }), true},
		"failed, goes on at the reset": {failed(func(a *SessionSnapshot) { a.UsageLimit = &SessionUsageLimit{AutoResume: true, ResetAt: &at} }), false},
		"failed, with a later message": {failed(func(a *SessionSnapshot) { a.LaterMessages = make([]LaterMessage, 1) }), false},
		"failed, waits for another":    {failed(func(a *SessionSnapshot) { a.WaitingOn = &SessionWaitingOn{Subagents: 1} }), false},
		"failed, asks for something": {failed(func(a *SessionSnapshot) {
			a.Progress = &SessionProgress{Needs: []SessionNeed{{Kind: NeedDecision, Text: "Which?", Since: at}}}
		}), true},
		"failed, with a proposal": {failed(func(a *SessionSnapshot) { a.SkillProposal = &SkillProposal{} }), true},
	} {
		if got := SessionOver(tc.a); got != tc.over {
			t.Errorf("%s: over = %v in the state %s", name, got, SessionHookState(tc.a))
		}
	}
}

func TestSessionKeptText(t *testing.T) {
	for want, k := range map[string]SessionKept{
		"uncommitted changes":         {Cause: KeepUncommitted},
		"1 commit on no remote":       {Cause: KeepUnpushed, Commits: 1},
		"2 commits on no remote":      {Cause: KeepUnpushed, Commits: 2},
		"pull request #7 is open":     {Cause: KeepOpenPR, PullRequest: 7},
		"branch feat/x is not merged": {Cause: KeepUnmerged, Branch: "feat/x"},
		"git could not be read":       {Cause: KeepGitUnknown},
	} {
		if got := k.Text(); got != want {
			t.Errorf("text = %q, want %q", got, want)
		}
	}
}

func TestArchiveFinishedDelay(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 24 * time.Hour, "24h": 24 * time.Hour, "off": 0, " OFF ": 0, "false": 0, "0": 0, "90m": 90 * time.Minute, "3d": 72 * time.Hour} {
		if got, err := (DaemonConfig{ArchiveFinishedAfter: raw}).ArchiveFinishedDelay(); err != nil || got != want {
			t.Errorf("%q = %s, %v; want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{"-1h", "soon"} {
		if _, err := (DaemonConfig{ArchiveFinishedAfter: raw}).ArchiveFinishedDelay(); err == nil || !strings.Contains(err.Error(), "archive_finished_after") {
			t.Errorf("%q: error = %v", raw, err)
		}
	}
}

func TestArchiveFailedDelay(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg  DaemonConfig
		want time.Duration
	}{
		"default":                            {DaemonConfig{}, DefaultArchiveFailedAfter},
		"shorter finished caps default":      {DaemonConfig{ArchiveFinishedAfter: "30m"}, 30 * time.Minute},
		"longer finished uses 2h default":    {DaemonConfig{ArchiveFinishedAfter: "3d"}, DefaultArchiveFailedAfter},
		"follows archive_finished_after off": {DaemonConfig{ArchiveFinishedAfter: "off"}, 0},
		"explicit overrides finished off":    {DaemonConfig{ArchiveFinishedAfter: "off", ArchiveFailedAfter: "2h"}, 2 * time.Hour},
		"explicit duration":                  {DaemonConfig{ArchiveFailedAfter: "45m"}, 45 * time.Minute},
		"explicit off":                       {DaemonConfig{ArchiveFailedAfter: "off"}, 0},
		"explicit OFF":                       {DaemonConfig{ArchiveFailedAfter: " OFF "}, 0},
		"explicit false":                     {DaemonConfig{ArchiveFailedAfter: "false"}, 0},
		"explicit zero":                      {DaemonConfig{ArchiveFailedAfter: "0"}, 0},
	} {
		if got, err := tc.cfg.ArchiveFailedDelay(); err != nil || got != tc.want {
			t.Errorf("%s: got %s, %v; want %s", name, got, err, tc.want)
		}
	}
	for _, raw := range []string{"-1h", "soon"} {
		if _, err := (DaemonConfig{ArchiveFailedAfter: raw}).ArchiveFailedDelay(); err == nil || !strings.Contains(err.Error(), "archive_failed_after") {
			t.Errorf("%q: error = %v", raw, err)
		}
	}
}

func TestEventWebhookConfigValidate(t *testing.T) {
	for _, c := range []EventWebhookConfig{{}, {Secret: "s"}, {URL: "http://127.0.0.1:9/x"}, {URL: "https://example.com", Events: EventWebhookTypes}} {
		if err := c.Validate(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for _, c := range []EventWebhookConfig{{URL: "example.com/hunter2"}, {URL: "ftp://example.com/hunter2"}, {URL: "http://%zz/hunter2"}, {Events: []string{"session.done"}}} {
		if err := c.Validate(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%+v: error = %v", c, err)
		}
	}
	if (EventWebhookConfig{}).Wants(HookSessionIdle) {
		t.Error("events wanted without a URL")
	}
}
