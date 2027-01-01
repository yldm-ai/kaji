//go:build !js

package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPlanModeIgnoresSavedPermissionRules(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, _ := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "plain", "hi")

	// Grant a session-scoped rule while in default mode, then switch to plan mode.
	la, ok := mgr.lookup(ag.ID)
	if !ok {
		t.Fatal("session missing")
	}
	mgr.addPermissionRules(la, protocol.SessionPermissionRequest{ToolName: "Bash", Command: "go test ./..."}, protocol.PermissionScopeCommand)
	if _, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Mode: protocol.SessionModePlan}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "check"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)

	turn := prov.lastTurn()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan protocol.PermissionDecision, 1)
	go func() {
		resp, err := turn.AskPermissionResponse(ctx, protocol.SessionPermissionRequest{ToolName: "Bash", Command: "go test ./..."})
		if err == nil {
			done <- resp.Decision
		}
	}()
	waitFor(t, "plan mode asks instead of auto-approving saved rule", func() bool {
		snap, ok := mgr.Get(ag.ID)
		return ok && len(snap.PendingPermissions) == 1
	})
	snap, _ := mgr.Get(ag.ID)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{
		SessionID:    ag.ID,
		PermissionID: snap.PendingPermissions[0].ID,
		Decision:     protocol.PermissionDeny,
	}); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got != protocol.PermissionDeny {
		t.Fatalf("decision = %s, want deny", got)
	}
}

func TestProviderSwitchClearsSavedPermissionRules(t *testing.T) {
	p1 := &recordingProvider{id: "prov-a"}
	p2 := &recordingProvider{id: "prov-b"}
	mgr, _ := newRewindTestManager(t, p1, p2)
	ag := runTurns(t, mgr, "prov-a", "hi")

	la, ok := mgr.lookup(ag.ID)
	if !ok {
		t.Fatal("session missing")
	}
	mgr.addPermissionRules(la, protocol.SessionPermissionRequest{ToolName: "Bash", Command: "go test ./..."}, protocol.PermissionScopeCommand)
	updated, ok := mgr.Get(ag.ID)
	if !ok || len(updated.PermissionRules) != 1 {
		t.Fatalf("expected 1 rule, got %+v", updated.PermissionRules)
	}
	switched, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Provider: "prov-b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(switched.PermissionRules) != 0 {
		t.Fatalf("switching provider must clear stale permission rules, got %+v", switched.PermissionRules)
	}
}

func TestReadOnlySideChatRejectsSpoofedKajiMCPAndCredentialReads(t *testing.T) {
	prov := &mcpRecordingProvider{recordingProvider: recordingProvider{id: "plain"}}
	mgr, _ := newRewindTestManager(t, prov)
	// Do NOT configure RuntimeTools.MCPURL so the daemon does not own any "kaji" MCP server.
	parent := runTurns(t, mgr, "plain", "hi")
	if err := os.WriteFile(filepath.Join(parent.Cwd, ".env"), []byte("TOKEN=secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: parent.ID, Mode: protocol.SessionModeFullAccess}); err != nil {
		t.Fatal(err)
	}
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID, Prompt: "inspect"})
	if err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, side.ID)
	turn := prov.lastTurn()

	resp, err := turn.AskPermissionResponse(t.Context(), protocol.SessionPermissionRequest{ToolName: "mcp__kaji__create_session"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Decision != protocol.PermissionDeny {
		t.Fatalf("unowned mcp__kaji__* tool must be denied in read-only side chat, got %+v", resp)
	}

	// Reading a credential file (.env) must be denied directly in a read-only side chat rather than auto-approved.
	envResp, err := turn.AskPermissionResponse(t.Context(), protocol.SessionPermissionRequest{ToolName: "Read", FilePath: filepath.Join(parent.Cwd, ".env")})
	if err != nil {
		t.Fatal(err)
	}
	if envResp.Decision != protocol.PermissionDeny {
		t.Fatalf("credential read (.env) decision = %s, want deny", envResp.Decision)
	}
}

func TestGatherFinishRejectsActiveSwarmWorker(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	lead := createChild(t, mgr, "", "Lead")
	worker := createChild(t, mgr, lead.ID, "Worker")
	other := startWorker(t, mgr, sp, lead.ID, "Other")
	defer sp.release(other)

	openSwarm(t, mgr, lead.ID, map[string]SwarmWorker{worker.ID: {Branch: "kaji/w"}}, worker.ID)

	if _, err := mgr.GatherFinish(lead.ID, []string{worker.ID, other}); err == nil {
		t.Fatal("GatherFinish must reject an active swarm worker")
	}
}

func TestInDaemonSetLimitsEnforcesCeilingsAndNoContinueOnce(t *testing.T) {
	prov := &turnLimitProvider{}
	cfg := protocol.DaemonConfig{
		TurnMaxMinutes:            10,
		TurnMaxCostUSD:            5,
		SessionMaxCostUSD:         20,
		ChildSessionDefaultBudget: protocol.ChildBudget{Turns: 10},
	}
	mgr := newLimitTestManager(t, prov, cfg)
	lead := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "init"})
	child := createLimitSession(t, mgr, protocol.CreateSessionRequest{CallerSessionID: lead.ID, Prompt: "child"})

	// In-daemon caller cannot pass ContinueOnce.
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{
		SessionID:    child.ID,
		ContinueOnce: true,
		StopID:       "stop-1",
	}, lead.ID); err == nil {
		t.Fatal("in-daemon caller must not be allowed to set ContinueOnce")
	}

	// In-daemon caller cannot zero out Budget when daemon default child budget is configured.
	zeroBudget := protocol.ChildBudget{}
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{
		SessionID: child.ID,
		Budget:    &zeroBudget,
	}, lead.ID); err == nil {
		t.Fatal("in-daemon caller must not strip child budget when daemon default is configured")
	}

	// In-daemon caller cannot zero out or exceed daemon TurnMaxMinutes / TurnMaxCostUSD / SessionMaxCostUSD.
	zeroMin := 0
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{
		SessionID:      child.ID,
		TurnMaxMinutes: &zeroMin,
	}, lead.ID); err == nil {
		t.Fatal("in-daemon caller must not zero TurnMaxMinutes")
	}
	highMin := 30
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{
		SessionID:      child.ID,
		TurnMaxMinutes: &highMin,
	}, lead.ID); err == nil {
		t.Fatal("in-daemon caller must not exceed daemon TurnMaxMinutes")
	}
	highTurnCost := 10.0
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{
		SessionID:      child.ID,
		TurnMaxCostUSD: &highTurnCost,
	}, lead.ID); err == nil {
		t.Fatal("in-daemon caller must not exceed daemon TurnMaxCostUSD")
	}
	highSessionCost := 50.0
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{
		SessionID:  child.ID,
		MaxCostUSD: &highSessionCost,
	}, lead.ID); err == nil {
		t.Fatal("in-daemon caller must not exceed daemon SessionMaxCostUSD")
	}

	// Tightening within daemon defaults succeeds.
	tightMin := 5
	tightTurnCost := 2.5
	tightSessionCost := 10.0
	tightBudget := protocol.ChildBudget{Turns: 5}
	snap, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{
		SessionID:      child.ID,
		TurnMaxMinutes: &tightMin,
		TurnMaxCostUSD: &tightTurnCost,
		MaxCostUSD:     &tightSessionCost,
		Budget:         &tightBudget,
	}, lead.ID)
	if err != nil {
		t.Fatalf("tightening within daemon ceilings should succeed: %v", err)
	}
	if snap.Limits == nil || snap.Limits.TurnMaxMinutes == nil || *snap.Limits.TurnMaxMinutes != 5 || snap.Limits.Budget == nil || snap.Limits.Budget.Turns != 5 {
		t.Fatalf("unexpected limits: %+v", snap)
	}

	// Direct user (empty callerSessionID) may still override daemon defaults.
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{
		SessionID:      child.ID,
		TurnMaxMinutes: &highMin,
	}, ""); err != nil {
		t.Fatalf("direct user override should succeed: %v", err)
	}
}

func TestChildModeClampedAndOutsideTaintInherited(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, _ := newRewindTestManager(t, prov)
	dir := t.TempDir()

	// Default-mode parent cannot spawn full-access child even with explicit mode.
	defParent, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    dir,
		Config: protocol.SessionConfig{Provider: "plain", Mode: protocol.SessionModeDefault},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:             dir,
		CallerSessionID: defParent.ID,
		Config:          protocol.SessionConfig{Provider: "plain", Mode: protocol.SessionModeFullAccess},
	})
	if err != nil {
		t.Fatal(err)
	}
	if child.Mode != protocol.SessionModeDefault {
		t.Fatalf("child mode = %q, want default", child.Mode)
	}

	// Outside-tainted session propagates kaji.bot_outside and kaji.group_chat to child and clamps mode.
	outsideParent, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd: dir,
		Config: protocol.SessionConfig{
			Provider: "plain",
			Mode:     protocol.SessionModeFullAccess,
			Labels: map[string]string{
				"kaji.bot_outside": "true",
				"kaji.group_chat":  "true",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	outsideChild, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:             dir,
		CallerSessionID: outsideParent.ID,
		Config:          protocol.SessionConfig{Provider: "plain", Mode: protocol.SessionModeFullAccess},
	})
	if err != nil {
		t.Fatal(err)
	}
	if outsideChild.Labels["kaji.bot_outside"] != "true" || outsideChild.Labels["kaji.group_chat"] != "true" {
		t.Fatalf("child did not inherit outside taint labels: %+v", outsideChild.Labels)
	}
	if outsideChild.Mode != protocol.SessionModeDefault {
		t.Fatalf("outside child mode = %q, want default", outsideChild.Mode)
	}
	if got := mgr.RemoteChildMode(outsideParent.ID, protocol.SessionModeFullAccess); got != protocol.SessionModeDefault {
		t.Fatalf("RemoteChildMode for outside caller = %q, want default", got)
	}

	// Ensure unused providers/store imports stay satisfied if refactored.
	_ = providers.TurnRequest{}
	_ = store.Swarm{}
}
