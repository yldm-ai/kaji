//go:build !js

package workflows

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

// The result of a step is what its session says once its subagents are done, not that it started them.
func TestStepIncludesTheSubagentsOfItsSession(t *testing.T) {
	for _, src := range []string{`
id: steps
steps:
  - id: ask
    kind: session
    provider: lead
    prompt: split the work
`, `
id: states
initial: ask
states:
  ask:
    kind: session
    provider: lead
    prompt: split the work
    on:
      ok:
        terminal: done
      error:
        terminal: failed
`} {
		p := &leadProvider{part: make(chan struct{})}
		reg := providers.NewRegistry(protocol.DaemonConfig{})
		reg.Register(p)
		st := openStore(t)
		am, err := session.NewManager(st, reg)
		if err != nil {
			t.Fatal(err)
		}
		p.sessions = am
		eng, w := newTestEngine(t, st, am)
		wf, err := eng.Save(protocol.WorkflowSpec{YAMLSource: src})
		if err != nil {
			t.Fatal(err)
		}
		run, err := eng.Run(wf.ID, t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		sessionID := w.waitFor(t, run.ID, func(r protocol.WorkflowRun) bool { return len(r.Steps) > 0 && r.Steps[0].SessionID != "" }).Steps[0].SessionID
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if snap, _ := am.Get(sessionID); snap.WaitingOn != nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the session of the step never waited for its subagent")
			}
		}
		time.Sleep(300 * time.Millisecond)
		if got, _, err := st.GetWorkflowRun(run.ID); err != nil || got.Status != "running" {
			t.Errorf("%s: while the subagent works the run is %s", wf.ID, got.Status)
		}
		close(p.part)
		if got := w.waitFor(t, run.ID, finished); got.Status != "completed" || got.Steps[0].Output != "all done" {
			t.Errorf("%s: %s with %q", wf.ID, got.Status, got.Steps[0].Output)
		}
	}
}
