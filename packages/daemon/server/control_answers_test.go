//go:build !js

package server

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// askingProvider replies with what follows "say:" in the prompt, and asks what follows "form:" in a question form. Told to go on, it is done, unless it is stubborn.
type askingProvider struct {
	*providers.MockProvider
	stubborn bool

	mu   sync.Mutex
	told []string
}

func (p *askingProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if text, ok := strings.CutPrefix(req.Prompt, "say:"); ok {
		sink.OnAssistantDelta(text)
		return providers.TurnResult{}, nil
	}
	told := req.Prompt
	if text, ok := strings.CutPrefix(req.Prompt, "form:"); ok {
		ans, err := req.AskQuestion(ctx, protocol.SessionQuestionRequest{SessionID: req.SessionID, Kind: "question", Title: "The agent needs your input", Questions: []protocol.SessionQuestionItem{{
			Header: "Next", Question: text, Options: []protocol.SessionQuestionOption{{Label: "Yes"}, {Label: "No"}},
		}}})
		if err != nil {
			return providers.TurnResult{}, err
		}
		// Codex, Pi, Muse and OMP take an answer without the approval for none.
		if told = ans.Answers["Next"]; !ans.Approved {
			told = "nothing"
		}
	}
	p.mu.Lock()
	p.told = append(p.told, told)
	p.mu.Unlock()
	if p.stubborn {
		sink.OnAssistantDelta("Should I push?")
	} else {
		sink.OnAssistantDelta("Pushed. The pull request is open.")
	}
	return providers.TurnResult{}, nil
}

func (p *askingProvider) heard() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.told)
}

// startAskingHost links a host whose sessions ask things to a new control center.
func startAskingHost(t *testing.T, stubborn bool) (center, host *Daemon, p *askingProvider, events <-chan protocol.HookEvent) {
	t.Helper()
	p = &askingProvider{MockProvider: providers.NewMockProvider(), stubborn: stubborn}
	host, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: idleMachine, Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	center, cl, events := startControlCenter(t, "[session.idle, session.question, session.auto_answered]")
	addControlHost(t, center, cl, "alpha", host)
	return center, host, p, events
}

// tickOften has the control center look around several times a second instead of every five seconds, for a test that waits for one look after another.
func tickOften(t *testing.T, d *Daemon) {
	stop, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(stop); <-done })
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case now := <-time.After(200 * time.Millisecond):
				d.control.tick(now)
			}
		}
	}()
}

func dispatch(t *testing.T, d *Daemon, prompt string, by protocol.WorkspaceProvenance) string {
	t.Helper()
	labels := map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: string(by)}.Label()}
	snap, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Labels: labels}, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return snap.ID
}

func about(id string) func(protocol.HookEvent) bool {
	return func(ev protocol.HookEvent) bool { return ev.Session != nil && ev.Session.ID == id }
}

func TestRoutineAsksAreAnswered(t *testing.T) {
	center, host, p, events := startAskingHost(t, false)
	tickOften(t, center)
	for _, c := range []struct{ prompt, told string }{
		{"say:The redirect is fixed and all tests pass.\n\nShould I push the branch and open a PR?", protocol.RoutineAnswer},
		{"form:Should I push the branch and open a PR?", "Yes"},
	} {
		id := dispatch(t, host, c.prompt, protocol.ProvenanceCLI)
		ev := nextControlEvent(t, events, "the answer", about(id))
		if ev.Type != protocol.HookSessionAnswered || ev.HostName != "alpha" || ev.Answer != c.told || len(ev.Needs) != 1 || !strings.Contains(ev.Summary, "Should I push the branch and open a PR?") {
			t.Fatalf("%q: event %+v", c.prompt, ev)
		}
		if ev = nextControlEvent(t, events, "the end", about(id)); ev.Type != protocol.HookSessionIdle {
			t.Fatalf("%q: after the answer came %+v", c.prompt, ev)
		}
		if told := p.heard(); !strings.HasPrefix(told[len(told)-1], c.told) {
			t.Errorf("%q: the session was told %q", c.prompt, told)
		}
		// The history of the task keeps it.
		waitFor(t, 10*time.Second, "the task history", func() bool {
			r, ok, err := host.store.TaskRecordOfSession(host.ServerID(), id)
			return err == nil && ok && slices.ContainsFunc(r.History, func(e protocol.TaskEvent) bool {
				return e.Type == protocol.HookSessionAnswered && strings.Contains(e.Detail, "Should I push")
			})
		})
	}
}

func TestRealDecisionsEscalate(t *testing.T) {
	center, host, p, events := startAskingHost(t, false)
	for prompt, state := range map[string]string{
		"say:The branch is ready.\n\nShould I drop the old users table and push?": protocol.HookStateBlocked,
		"form:Should I delete the staging bucket?":                                protocol.HookStateNeedsInput,
	} {
		id := dispatch(t, host, prompt, protocol.ProvenanceCLI)
		ev := nextControlEvent(t, events, "the question", about(id))
		if ev.Type != protocol.HookSessionQuestion || ev.State != state {
			t.Fatalf("%q: event %+v", prompt, ev)
		}
		center.control.tick(time.Now().Add(11 * time.Minute))
		ev = nextControlEvent(t, events, "the escalation", about(id))
		if ev.Type != protocol.HookSessionStuck || ev.HostName != "alpha" || ev.ServerID != host.ServerID() || len(ev.Needs) != 1 || !strings.Contains(ev.Summary, id) || !strings.Contains(ev.Summary, "on alpha") || !strings.Contains(ev.Summary, ev.Needs[0].Text[len(ev.Needs[0].Text)-20:len(ev.Needs[0].Text)-1]) {
			t.Fatalf("%q: event %+v", prompt, ev)
		}
		if _, err := host.autoAnswer(id); err == nil {
			t.Errorf("%q: the host answered it", prompt)
		}
	}
	if told := p.heard(); len(told) > 0 {
		t.Errorf("a decision was answered with %q", told)
	}
}

func TestRoutineAsksThatStayOpen(t *testing.T) {
	center, host, p, events := startAskingHost(t, true)
	tickOften(t, center)
	const ask = "say:Should I push?"

	// A person reads the reply of a session they started in the app.
	id := dispatch(t, host, ask, protocol.ProvenanceUser)
	if ev := nextControlEvent(t, events, "the end", about(id)); ev.Type != protocol.HookSessionIdle {
		t.Fatalf("the session of a person: %+v", ev)
	}

	// One that asks again and again is left to a person.
	id = dispatch(t, host, ask, protocol.ProvenanceCLI)
	// A question does not wait for the events before it to be delivered, so what counts is the wait that each event is about.
	var answered []time.Time
	var asked time.Time
	for range routineAnswersMost + 1 {
		ev := nextControlEvent(t, events, "the answers and the question", about(id))
		if ev.NeedsInputSince == nil {
			t.Fatalf("event %+v", ev)
		}
		switch ev.Type {
		case protocol.HookSessionAnswered:
			answered = append(answered, *ev.NeedsInputSince)
		case protocol.HookSessionQuestion:
			asked = *ev.NeedsInputSince
		default:
			t.Fatalf("event %+v", ev)
		}
	}
	if len(answered) != routineAnswersMost || slices.ContainsFunc(answered, func(at time.Time) bool { return !at.Before(asked) }) {
		t.Fatalf("a person is asked about the wait since %v, and answered were those since %v", asked, answered)
	}

	if _, err := center.cfgMgr.SetConfigValue("control_center.auto_answer", "off"); err != nil {
		t.Fatal(err)
	}
	id = dispatch(t, host, ask, protocol.ProvenanceCLI)
	if ev := nextControlEvent(t, events, "the question", about(id)); ev.Type != protocol.HookSessionQuestion {
		t.Fatalf("switched off: %+v", ev)
	}
	if n := len(p.heard()); n != routineAnswersMost {
		t.Errorf("%d answers, want %d", n, routineAnswersMost)
	}
	if _, err := center.cfgMgr.SetConfigValue("control_center.auto_answer", "maybe"); err == nil {
		t.Error("a wrong value is taken")
	}
}

// The need that a session reports is answered by a message, and so is one on the control center's own computer.
func TestReportedRoutineNeedIsAnswered(t *testing.T) {
	center, cl, events := startControlCenter(t, "[session.question, session.auto_answered]")
	tickOften(t, center)
	id := dispatch(t, center, "hello", protocol.ProvenanceCLI)
	waitFor(t, 20*time.Second, "the turn to end", func() bool {
		s, ok := center.sessions.Get(id)
		return ok && s.Status == protocol.SessionStatusIdle && s.LastSequence > 0
	})
	report := func(kind, text string) {
		t.Helper()
		if _, err := cl.ReportSessionProgress(t.Context(), protocol.SessionProgressReport{SessionID: id, Phase: protocol.PhaseBlocked, Needs: []protocol.SessionNeed{{Kind: kind, Text: text, Routine: true}}}); err != nil {
			t.Fatal(err)
		}
	}
	report(protocol.NeedDecision, "Use tabs or a list for the settings?")
	if ev := nextControlEvent(t, events, "the question", about(id)); ev.Type != protocol.HookSessionQuestion {
		t.Fatalf("a decision: %+v", ev)
	}
	report(protocol.NeedApproval, "Approval to push the branch and open a pull request")
	if ev := nextControlEvent(t, events, "the answer", func(ev protocol.HookEvent) bool { return about(id)(ev) && ev.Type != protocol.HookSessionResolved }); ev.Type != protocol.HookSessionAnswered {
		t.Fatalf("an approval: %+v", ev)
	}
}
