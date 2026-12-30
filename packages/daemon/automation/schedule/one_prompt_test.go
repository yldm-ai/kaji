//go:build !js

package schedule

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// promptLog is an agent that keeps every prompt it got. Its first turn begins its work and then ends as fail says, once cut is closed.
type promptLog struct {
	providers.Provider
	fail  error
	began chan struct{}
	cut   chan struct{}

	mu      sync.Mutex
	prompts []string
}

func newPromptLog(fail error) *promptLog {
	return &promptLog{Provider: providers.NewMockProvider(), fail: fail, began: make(chan struct{}), cut: make(chan struct{})}
}

func (*promptLog) ID() string { return "prompt-log" }

func (p *promptLog) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.Provider.Snapshot(ctx)
	s.Provider = p.ID()
	return s
}

func (p *promptLog) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.prompts = append(p.prompts, req.Prompt)
	first := len(p.prompts) == 1
	p.mu.Unlock()
	if !first {
		sink.OnAssistantDelta("done")
		return providers.TurnResult{LastText: "done"}, nil
	}
	sink.OnAssistantDelta("half of the")
	close(p.began)
	<-p.cut
	return providers.TurnResult{}, p.fail
}

func (p *promptLog) received() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.prompts)
}

func (p *promptLog) registry() *providers.Registry {
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	return reg
}

// after returns the fixture of the daemon that comes up after f on the same database and with the same agent, as the server starts it.
func (p *promptLog) after(t *testing.T, f *fixture) *fixture {
	t.Helper()
	f.runner.Close()
	am, err := session.NewManager(f.st, p.registry())
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(f.st, am, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	r.ResumeRuns()
	am.ResumeHeldTurns()
	am.ResumeRecoveredSessions("go on")
	return &fixture{st: f.st, sessions: am, runner: r}
}

// lookAgain is everything that may start a run by itself: the fire of its time, and a look at the clock after a sleep.
func (f *fixture) lookAgain(id string) {
	f.runner.fire(id)
	f.runner.reconcile(time.Now().Add(time.Hour), true)
	time.Sleep(100 * time.Millisecond)
}

// The agent gets the prompt of a run once, however often the daemon is replaced while the run goes on and whatever looks at the schedule meanwhile.
func TestAContinuedRunNeverSendsItsPromptTwice(t *testing.T) {
	agent := newPromptLog(errors.New("signal: killed"))
	f := newFixtureWith(t, agent.registry())
	at := time.Now().Add(-time.Minute).UTC()
	sc, err := f.st.SaveSchedule(protocol.Schedule{ID: "sched-1", Name: "Once", Prompt: "water the plants", Provider: agent.ID(), Cwd: t.TempDir(), At: &at})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.fire(sc.ID)
	<-agent.began
	f.sessions.HoldTurnsForClose()
	f.sessions.CaptureRunningForRestart()
	close(agent.cut)
	time.Sleep(50 * time.Millisecond)

	next := agent.after(t, f)
	next.lookAgain(sc.ID)
	if done := next.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.Completed }); done.LastStatus != protocol.ScheduleRunCompleted {
		t.Fatalf("the run ended %q", done.LastStatus)
	}
	last := agent.after(t, next)
	last.lookAgain(sc.ID)
	if got := agent.received(); len(got) != 2 || got[1] != "go on" {
		t.Fatalf("the agent got %q", got)
	}
	if all := last.sessions.List("", true); len(all) != 1 {
		t.Fatalf("%d sessions for one run", len(all))
	}
}

// A run whose session waits for its usage limit is the only one of its schedule until the session went on, also after an update.
func TestASessionThatWaitsForItsLimitIsNotStartedBesideItself(t *testing.T) {
	agent := newPromptLog(&providers.UsageLimitError{Message: "You've hit your limit", ResetAt: time.Now().Add(time.Hour)})
	close(agent.cut)
	f := newFixtureWith(t, agent.registry())
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Prompt: "water the plants", Provider: agent.ID(), Cwd: t.TempDir(), Cron: "0 0 1 7 *"})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.fire(sc.ID)
	waits := func(f *fixture) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			all := f.sessions.List("", true)
			if len(all) > 1 {
				t.Fatalf("%d sessions for one run", len(all))
			}
			if len(all) == 1 {
				if _, waiting := f.sessions.PendingResume(all[0].ID); waiting {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("no session waits: %+v", all)
			}
		}
	}
	waits(f)
	f.lookAgain(sc.ID)
	waits(f)
	next := agent.after(t, f)
	next.lookAgain(sc.ID)
	waits(next)
	if got, runs := agent.received(), next.runs(t, sc.ID); len(got) != 1 || len(runs) != 1 || runs[0].Status != protocol.ScheduleRunRunning {
		t.Fatalf("the agent got %q, runs %+v", got, runs)
	}
}
