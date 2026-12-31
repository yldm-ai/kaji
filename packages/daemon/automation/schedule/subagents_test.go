//go:build !js

package schedule

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// leadProvider starts a subagent when it is told to split the work and ends its turn. The subagent works until part is closed.
type leadProvider struct {
	sessions *session.Manager
	part     chan struct{}
}

func (*leadProvider) ID() string { return "lead" }
func (*leadProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "lead", Status: protocol.ProviderStatusReady, Enabled: true}
}
func (*leadProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (*leadProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p *leadProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	text := "all done"
	switch {
	case strings.Contains(req.Prompt, "split the work"):
		if _, err := p.sessions.Create(protocol.CreateSessionRequest{CallerSessionID: req.SessionID, NotifyOnFinish: true, Cwd: req.Cwd, Prompt: "one part", Config: protocol.SessionConfig{Provider: "lead", Title: "Part"}}); err != nil {
			return providers.TurnResult{}, err
		}
		text = "started a subagent"
	case req.Prompt == "one part":
		select {
		case <-p.part:
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
		text = "part done"
	}
	sink.OnAssistantDelta(text)
	return providers.TurnResult{LastText: text}, nil
}

func newLeadFixture(t *testing.T) (*fixture, *leadProvider) {
	t.Helper()
	p := &leadProvider{part: make(chan struct{})}
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	f := newFixtureWith(t, reg)
	p.sessions = f.sessions
	return f, p
}

// waitForSubagent returns the running run of sc once its session ended its turn to wait for the subagent.
func (f *fixture) waitForSubagent(t *testing.T, sc protocol.Schedule) protocol.ScheduleRun {
	t.Helper()
	started, err := f.runner.RunOnce(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		run, _, err := f.st.GetScheduleRun(started.ID)
		if err != nil {
			t.Fatal(err)
		}
		if snap, ok := f.sessions.Get(run.SessionID); ok && snap.WaitingOn != nil {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("its session never waited: %+v", run)
		}
	}
}

func TestRunIncludesTheSubagentsOfItsSession(t *testing.T) {
	f, p := newLeadFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "split the work", Provider: "lead", Cwd: t.TempDir(), ArchiveOnFinish: true})
	if err != nil {
		t.Fatal(err)
	}
	run := f.waitForSubagent(t, sc)
	time.Sleep(300 * time.Millisecond)
	if got, _, _ := f.st.GetScheduleRun(run.ID); got.Status != protocol.ScheduleRunRunning {
		t.Errorf("while the subagent works the run is %s: %q", got.Status, got.Summary)
	}
	if snap, _ := f.sessions.Get(run.SessionID); snap.Archived {
		t.Error("the session was archived while its subagent works")
	}
	close(p.part)
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.LastStatus != "" })
	if got, _, _ := f.st.GetScheduleRun(run.ID); got.Status != protocol.ScheduleRunCompleted || got.Summary != "all done" {
		t.Errorf("the run ended as %s: %q", got.Status, got.Summary)
	}
}

// The time limit stops the operation of the run, as here.
func TestTimeLimitCoversTheSubagents(t *testing.T) {
	f, _ := newLeadFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Nightly", Cron: "0 0 1 1 *", Prompt: "split the work", Provider: "lead", Cwd: t.TempDir(), TimeLimitMinutes: 30})
	if err != nil {
		t.Fatal(err)
	}
	run := f.waitForSubagent(t, sc)
	f.sessions.StopOperation(run.SessionID, protocol.ScheduleRunSource(run.ID))
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.LastStatus != "" })
	if got, _, _ := f.st.GetScheduleRun(run.ID); got.Status != protocol.ScheduleRunFailed {
		t.Errorf("the stopped run ended as %s: %q", got.Status, got.Summary)
	}
}

// A heartbeat goes into a session that has its own work, so its round is over with its turn and the next one can ask about that work again.
func TestHeartbeatDoesNotWaitForTheSubagentsOfItsSession(t *testing.T) {
	f, p := newLeadFixture(t)
	defer close(p.part)
	lead, err := f.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Prompt: "split the work", Config: protocol.SessionConfig{Provider: "lead"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.sessions.WaitForFinish(t.Context(), lead.ID); err != nil {
		t.Fatal(err)
	}
	sc, err := f.runner.Create(protocol.Schedule{Name: "Check in", Cron: "0 0 1 1 *", Prompt: "how far are they?", TargetSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	if run := f.runAndSettle(t, sc.ID); run.Status != protocol.ScheduleRunCompleted || run.Summary != "all done" {
		t.Fatalf("%+v", run)
	}
	if snap, _ := f.sessions.Get(lead.ID); snap.WaitingOn == nil {
		t.Fatal("the session no longer waits for its subagent")
	}
}
