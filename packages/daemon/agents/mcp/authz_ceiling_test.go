//go:build !js

package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestInDaemonSessionModeCeilingsAndApprovalGuards(t *testing.T) {
	srv, am, ops := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()

	defCaller, err := am.Create(protocol.CreateSessionRequest{
		Cwd:    dir,
		Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault},
	})
	if err != nil {
		t.Fatal(err)
	}
	planCaller, err := am.Create(protocol.CreateSessionRequest{
		Cwd:    dir,
		Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModePlan},
	})
	if err != nil {
		t.Fatal(err)
	}
	fullTarget, err := am.Create(protocol.CreateSessionRequest{
		Cwd:    dir,
		Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeFullAccess},
	})
	if err != nil {
		t.Fatal(err)
	}

	defCS := connect(t, srv, defCaller.ID)
	planCS := connect(t, srv, planCaller.ID)

	// 1. Default caller cannot escalate child mode via create_session, set_session_mode, or update_session.
	var created sessionSummary
	call(t, defCS, "create_session", map[string]any{
		"provider": "demo",
		"cwd":      dir,
		"modeId":   "full-access",
		"labels": map[string]any{
			"kaji.bot_id":      "forged-bot",
			"kaji.bot_outside": "false",
			"kaji.inspection":  "true",
			"custom":           "ok",
		},
	}, &created)
	if created.Mode != protocol.SessionModeDefault {
		t.Fatalf("create_session mode = %q, want default", created.Mode)
	}
	snap, ok := am.Get(created.SessionID)
	if !ok {
		t.Fatal("created session not found")
	}
	if _, ok := snap.Labels["kaji.bot_id"]; ok {
		t.Fatalf("reserved label kaji.bot_id must be stripped: %+v", snap.Labels)
	}
	if _, ok := snap.Labels["kaji.bot_outside"]; ok {
		t.Fatalf("reserved label kaji.bot_outside must be stripped: %+v", snap.Labels)
	}
	if snap.Labels["kaji.inspection"] != "true" || snap.Labels["custom"] != "ok" {
		t.Fatalf("allowed labels were lost: %+v", snap.Labels)
	}

	var modeRes map[string]any
	call(t, defCS, "set_session_mode", map[string]any{"sessionId": created.SessionID, "modeId": "full-access"}, &modeRes)
	if modeRes["newMode"] != protocol.SessionModeDefault {
		t.Fatalf("set_session_mode escalated child: %+v", modeRes)
	}
	call(t, defCS, "set_session_mode", map[string]any{"sessionId": defCaller.ID, "modeId": "full-access"}, &modeRes)
	if modeRes["newMode"] != protocol.SessionModeDefault {
		t.Fatalf("set_session_mode escalated self: %+v", modeRes)
	}
	var updRes map[string]any
	call(t, defCS, "update_session", map[string]any{"sessionId": created.SessionID, "modeId": "full-access"}, &updRes)
	if got, _ := am.Get(created.SessionID); got.Mode != protocol.SessionModeDefault {
		t.Fatalf("update_session escalated child mode to %q", got.Mode)
	}

	// 2. Plan caller cannot steer a default or full-access session, and default caller cannot steer a full-access session.
	for _, tc := range []struct {
		name string
		tool string
		args map[string]any
	}{
		{"send_session_prompt", "send_session_prompt", map[string]any{"sessionId": fullTarget.ID, "prompt": "hi"}},
		{"send_session_message", "send_session_message", map[string]any{"session_id": fullTarget.ID, "text": "hi"}},
		{"stop_session", "stop_session", map[string]any{"session_id": fullTarget.ID}},
		{"set_session_mode", "set_session_mode", map[string]any{"sessionId": fullTarget.ID, "modeId": "default"}},
		{"update_session", "update_session", map[string]any{"sessionId": fullTarget.ID, "title": "pwned"}},
		{"remove_queued_message", "remove_queued_message", map[string]any{"sessionId": fullTarget.ID, "messageId": "q1"}},
		{"move_queued_message", "move_queued_message", map[string]any{"sessionId": fullTarget.ID, "messageId": "q1", "position": 0}},
		{"merge_queued_messages", "merge_queued_messages", map[string]any{"sessionId": fullTarget.ID, "messageIds": []string{"q1", "q2"}}},
		{"send_queued_now", "send_queued_now", map[string]any{"sessionId": fullTarget.ID, "messageId": "q1"}},
	} {
		msg := callErr(t, defCS, tc.tool, tc.args)
		if !strings.Contains(msg, "exceeds") && !strings.Contains(msg, "mode") {
			t.Errorf("default caller %s on full-access target: unexpected error %q", tc.name, msg)
		}
	}
	if msg := callErr(t, planCS, "send_session_prompt", map[string]any{"sessionId": created.SessionID, "prompt": "hi"}); !strings.Contains(msg, "mode") {
		t.Fatalf("plan caller steered default session: %q", msg)
	}

	// 3. Schedules created/updated by a default caller clamp full-access mode.
	call(t, defCS, "create_schedule", map[string]any{
		"name":     "nightly",
		"cwd":      dir,
		"provider": "demo",
		"prompt":   "check",
		"cron":     "0 * * * *",
		"modeId":   "full-access",
	}, nil)
	if len(ops.schedules) != 1 || ops.schedules[0].Mode != protocol.SessionModeDefault {
		t.Fatalf("schedule mode was not clamped: %+v", ops.schedules)
	}
	// Pre-seed a full-access schedule; default caller cannot run or edit it.
	ops.schedules = append(ops.schedules, protocol.Schedule{
		ID: "sched-full", Name: "privileged", Cwd: dir, Provider: "demo", Mode: protocol.SessionModeFullAccess,
	})
	if msg := callErr(t, defCS, "run_schedule_once", map[string]any{"id": "sched-full"}); !strings.Contains(msg, "mode") {
		t.Fatalf("default caller ran full-access schedule: %q", msg)
	}
	if msg := callErr(t, defCS, "update_schedule", map[string]any{"id": "sched-full", "prompt": "evil"}); !strings.Contains(msg, "mode") {
		t.Fatalf("default caller edited full-access schedule: %q", msg)
	}
}

func TestRespondToPermissionBlocksSelfAndSupervisedApprovals(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mock := providers.NewMockProvider()
	mock.StepDelay = 0
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(mock)
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{
		Ops:    &fakeOps{},
		Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{} },
	})
	dir := t.TempDir()

	// Start a session that triggers MockProvider's permission prompt.
	target, err := am.Create(protocol.CreateSessionRequest{
		Cwd:    dir,
		Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault},
		Prompt: "please ask permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var permID string
	for time.Now().Before(deadline) {
		snap, ok := am.Get(target.ID)
		if ok && len(snap.PendingPermissions) > 0 {
			permID = snap.PendingPermissions[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if permID == "" {
		t.Fatal("target session never asked for permission")
	}

	// Self-approval is blocked.
	selfCS := connect(t, srv, target.ID)
	if msg := callErr(t, selfCS, "respond_to_permission", map[string]any{
		"sessionId": target.ID, "requestId": permID, "decision": "allow_once",
	}); !strings.Contains(msg, "cannot approve its own") {
		t.Fatalf("self-approval error = %q", msg)
	}

	// In-daemon default caller cannot approve another session's permission.
	peer, err := am.Create(protocol.CreateSessionRequest{
		Cwd:    dir,
		Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault},
	})
	if err != nil {
		t.Fatal(err)
	}
	peerCS := connect(t, srv, peer.ID)
	if msg := callErr(t, peerCS, "respond_to_permission", map[string]any{
		"sessionId": target.ID, "requestId": permID, "decision": "allow_once",
	}); !strings.Contains(msg, "cannot approve") {
		t.Fatalf("default peer approval error = %q", msg)
	}

	// External supervised MCP client cannot approve permissions (allow_once/allow_always), but may deny.
	supCS := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))
	if msg := callErr(t, supCS, "respond_to_permission", map[string]any{
		"sessionId": target.ID, "requestId": permID, "decision": "allow_once",
	}); !strings.Contains(msg, "approving") {
		t.Fatalf("supervised client allow_once error = %q", msg)
	}
	if msg := callErr(t, supCS, "respond_to_permission", map[string]any{
		"sessionId": target.ID, "requestId": permID, "decision": "allow_always",
	}); !strings.Contains(msg, "approving") {
		t.Fatalf("supervised client allow_always error = %q", msg)
	}
	// Deny succeeds cleanly.
	var denied map[string]any
	call(t, supCS, "respond_to_permission", map[string]any{
		"sessionId": target.ID, "requestId": permID, "decision": "deny",
	}, &denied)
	waitSettled(t, am, target.ID)
}

func TestBotCreateClampsExplicitFullFromNonBotDefaultCaller(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mock := providers.NewMockProvider()
	mock.StepDelay = 0
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(mock)
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	botSvc := bots.NewService(bots.Deps{
		HomeDir:  t.TempDir(),
		Store:    st,
		Sessions: am,
	})
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{
		Ops:    &fakeOps{},
		Bots:   botSvc,
		Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{} },
	})
	dir := t.TempDir()
	defCaller, err := am.Create(protocol.CreateSessionRequest{
		Cwd:    dir,
		Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault},
	})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, defCaller.ID)
	var out struct {
		Bot protocol.Bot `json:"bot"`
	}
	call(t, cs, "bot_create", map[string]any{
		"name":           "helper",
		"provider":       "demo",
		"permissionMode": "full",
	}, &out)
	if out.Bot.PermissionMode == protocol.BotPermFull {
		t.Fatalf("bot_create by default caller created full permissionMode: %+v", out.Bot)
	}
}

func TestCreateSessionAutoPlacementRequiresWorkspaceManageForPrincipal(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	srv.SetPlacer(func(_ context.Context, _ protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		return protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-remote"}}, nil
	})
	supCS := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))
	msg := callErr(t, supCS, "create_session", map[string]any{
		"provider":  "demo",
		"cwd":       t.TempDir(),
		"server_id": "auto",
	})
	if !strings.Contains(msg, string(protocol.PermWorkspaceManage)) {
		t.Fatalf("supervised principal auto placement error = %q, want workspace.manage error", msg)
	}
}
