//go:build !js

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browsertools"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session/prwatch"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func mcpHTTPPost(t *testing.T, handler http.Handler, rawURL string, headers map[string]string, body any, ctxFn func(context.Context) context.Context) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, rawURL, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if ctxFn != nil {
		req = req.WithContext(ctxFn(req.Context()))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestMCPSessionIDBoundToOwner(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	h := srv

	pA := presetPrincipal(t, protocol.MCPClientFull)
	pA.ID = "pr-a"
	pB := presetPrincipal(t, protocol.MCPClientRead)
	pB.ID = "pr-b"
	withP := func(p protocol.AccessPrincipal) func(context.Context) context.Context {
		return func(ctx context.Context) context.Context { return WithPrincipal(ctx, p) }
	}

	initBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1"},
		},
	}

	// Principal A initializes a session.
	rec := mcpHTTPPost(t, h, "/mcp", nil, initBody, withP(pA))
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize status = %d body=%s", rec.Code, rec.Body.String())
	}
	sidA := rec.Header().Get("Mcp-Session-Id")
	if sidA == "" {
		t.Fatal("missing Mcp-Session-Id header from initialize")
	}

	// Principal B cannot hijack Principal A's Mcp-Session-Id via POST, GET, or DELETE.
	listReq := map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{}}
	hijackPost := mcpHTTPPost(t, h, "/mcp", map[string]string{"Mcp-Session-Id": sidA}, listReq, withP(pB))
	if hijackPost.Code != http.StatusNotFound {
		t.Fatalf("cross-principal POST status = %d, want 404 (body=%s)", hijackPost.Code, hijackPost.Body.String())
	}

	getReq := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	getReq.Header.Set("Accept", "text/event-stream")
	getReq.Header.Set("Mcp-Session-Id", sidA)
	getReq = getReq.WithContext(WithPrincipal(getReq.Context(), pB))
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusNotFound {
		t.Fatalf("cross-principal GET status = %d, want 404", getRec.Code)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/mcp", nil)
	delReq.Header.Set("Mcp-Session-Id", sidA)
	delReq = delReq.WithContext(WithPrincipal(delReq.Context(), pB))
	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNotFound {
		t.Fatalf("cross-principal DELETE status = %d, want 404", delRec.Code)
	}

	// Principal A's session must still be alive and owned by A.
	ownPost := mcpHTTPPost(t, h, "/mcp", map[string]string{"Mcp-Session-Id": sidA}, listReq, withP(pA))
	if ownPost.Code != http.StatusOK {
		t.Fatalf("owner POST after rejected hijack = %d, want 200", ownPost.Code)
	}

	// In-daemon sessions also cannot share or hijack each other's Mcp-Session-Id or overwrite A's session via resume.
	s1, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	withCaller := func(id string) func(context.Context) context.Context {
		return func(ctx context.Context) context.Context { return WithCaller(ctx, id) }
	}
	rec1 := mcpHTTPPost(t, h, "/mcp", nil, initBody, withCaller(s1.ID))
	if rec1.Code != http.StatusOK {
		t.Fatalf("caller s1 initialize = %d", rec1.Code)
	}
	sid1 := rec1.Header().Get("Mcp-Session-Id")
	if sid1 == "" {
		t.Fatal("missing sid1")
	}
	if r := mcpHTTPPost(t, h, "/mcp", map[string]string{"Mcp-Session-Id": sid1}, listReq, withCaller(s2.ID)); r.Code != http.StatusNotFound {
		t.Fatalf("caller s2 hijack of s1 status = %d, want 404", r.Code)
	}
	if r := mcpHTTPPost(t, h, "/mcp", map[string]string{"Mcp-Session-Id": sidA}, listReq, withCaller(s2.ID)); r.Code != http.StatusNotFound {
		t.Fatalf("caller s2 hijack of principal A status = %d, want 404", r.Code)
	}

	// Synthetic resumed sessions per caller are bounded by maxResumedSessionsPerCaller.
	for i := 0; i < maxResumedSessionsPerCaller; i++ {
		synthID := "RESUMEDSYNTHSESSIONID23456" + string(rune('A'+i))
		r := mcpHTTPPost(t, h, "/mcp", map[string]string{"Mcp-Session-Id": synthID}, listReq, withCaller(s2.ID))
		if r.Code != http.StatusOK {
			t.Fatalf("resumed session #%d status = %d, want 200 (body=%s)", i, r.Code, r.Body.String())
		}
	}
	overCap := mcpHTTPPost(t, h, "/mcp", map[string]string{"Mcp-Session-Id": "RESUMEDSYNTHSESSIONID23456Z"}, listReq, withCaller(s2.ID))
	if overCap.Code != http.StatusNotFound {
		t.Fatalf("resumed session beyond cap status = %d, want 404", overCap.Code)
	}
}

func TestRespondToPermissionAuthorization(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()

	asking, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault}})
	if err != nil {
		t.Fatal(err)
	}
	fullSess, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeFullAccess}})
	if err != nil {
		t.Fatal(err)
	}

	askingCS := connect(t, srv, asking.ID)
	fullSessCS := connect(t, srv, fullSess.ID)
	supervisedCS := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))
	fullPrincipalCS := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))

	// Self-approval is refused even for a full-access session.
	if msg := callErr(t, fullSessCS, "respond_to_permission", map[string]any{"sessionId": fullSess.ID, "requestId": "perm-1", "decision": "allow_once"}); !strings.Contains(msg, "cannot approve its own") {
		t.Fatalf("self-approval error = %q", msg)
	}

	// An asking session cannot approve another session's permission request.
	if msg := callErr(t, askingCS, "respond_to_permission", map[string]any{"sessionId": other.ID, "requestId": "perm-1", "decision": "allow_once"}); !strings.Contains(msg, "asks for approval") {
		t.Fatalf("asking session approval error = %q", msg)
	}

	// A supervised outside principal cannot approve permissions.
	if msg := callErr(t, supervisedCS, "respond_to_permission", map[string]any{"sessionId": other.ID, "requestId": "perm-1", "decision": "allow_once"}); !strings.Contains(msg, "full-access ceiling") {
		t.Fatalf("supervised principal approval error = %q", msg)
	}

	// App-permission requests cannot be answered over MCP even by a full-access principal (DisallowApp enforced atomically in Manager.ResolvePermission).
	appDone := make(chan error, 1)
	go func() {
		_, err := am.AskApp(context.Background(), other.ID, protocol.ComputerApp{Name: "Mail"})
		appDone <- err
	}()
	var appPermID string
	for i := 0; i < 100 && appPermID == ""; i++ {
		for _, p := range am.PendingPermissions() {
			if p.SessionID == other.ID && p.Request.App != nil {
				appPermID = p.Request.ID
				break
			}
		}
		if appPermID == "" {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if appPermID == "" {
		t.Fatal("pending app permission did not appear")
	}
	if msg := callErr(t, fullPrincipalCS, "respond_to_permission", map[string]any{"sessionId": other.ID, "requestId": appPermID, "decision": "allow_once"}); !strings.Contains(msg, "only the user") {
		t.Fatalf("app permission via MCP error = %q", msg)
	}
	// User-side ResolvePermission (DisallowApp == false) resolves it cleanly.
	if err := am.ResolvePermission(protocol.PermissionResponseRequest{SessionID: other.ID, PermissionID: appPermID, Decision: protocol.PermissionDeny}); err != nil {
		t.Fatal(err)
	}
	<-appDone
}

func TestAskingSessionCannotEscalateModes(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()

	caller, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, caller.ID)

	// set_session_mode clamps full-access to default.
	var modeRes map[string]any
	call(t, cs, "set_session_mode", map[string]any{"sessionId": caller.ID, "modeId": "full-access"}, &modeRes)
	if modeRes["newMode"] != protocol.SessionModeDefault {
		t.Fatalf("set_session_mode escalated to %v", modeRes["newMode"])
	}

	// update_session clamps full-access to default.
	var updated sessionSummary
	call(t, cs, "update_session", map[string]any{"sessionId": caller.ID, "modeId": "bypassPermissions"}, &updated)
	if updated.Mode != protocol.SessionModeDefault {
		t.Fatalf("update_session escalated to %q", updated.Mode)
	}

	// create_session clamps explicit full-access to default.
	var child sessionSummary
	call(t, cs, "create_session", map[string]any{"title": "Child", "modeId": "full-access", "notifyOnFinish": false}, &child)
	if child.Mode != protocol.SessionModeDefault {
		t.Fatalf("create_session escalated child mode to %q", child.Mode)
	}

	// create_schedule clamps explicit full-access to default.
	var sc protocol.Schedule
	call(t, cs, "create_schedule", map[string]any{"every": "1h", "prompt": "check", "modeId": "full-access"}, &sc)
	if sc.Mode != protocol.SessionModeDefault {
		t.Fatalf("create_schedule escalated mode to %q", sc.Mode)
	}
}

func TestSupervisedPrincipalModeCeilingAcrossAllSessionTools(t *testing.T) {
	srv, am, ops := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	srv.deps.ChangeRequests = prwatch.New(prwatch.Deps{})

	full, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeFullAccess}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := am.Deliver(protocol.SendSessionMessageRequest{SessionID: full.ID, Text: "hang forever"}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = am.Abort(full.ID) }()
	q1, err := am.Deliver(protocol.SendSessionMessageRequest{SessionID: full.ID, Text: "first"})
	if err != nil || len(q1.Session.QueuedMessages) < 1 {
		t.Fatalf("q1=%+v err=%v", q1, err)
	}
	q2, err := am.Deliver(protocol.SendSessionMessageRequest{SessionID: full.ID, Text: "second"})
	if err != nil || len(q2.Session.QueuedMessages) < 2 {
		t.Fatalf("q2=%+v err=%v", q2, err)
	}
	m1, m2 := q2.Session.QueuedMessages[0].ID, q2.Session.QueuedMessages[1].ID

	// Seed a paused full-access schedule and a heartbeat targeting full.
	ops.schedules = []protocol.Schedule{
		{ID: "sched-full", Name: "Full", EveryMs: 60000, Prompt: "go", Provider: "demo", Mode: protocol.SessionModeFullAccess, Cwd: dir, Paused: true},
		{ID: "beat-full", Name: "Beat", EveryMs: 60000, Prompt: "ping", TargetSessionID: full.ID, Paused: true},
	}

	p := presetPrincipal(t, protocol.MCPClientSupervised)
	p.Permissions = append(slices.Clone(p.Permissions), protocol.PermAutomationManage)
	cs := connectPrincipal(t, srv, p)

	for tool, args := range map[string]map[string]any{
		"cancel_session":             {"sessionId": full.ID},
		"stop_session":               {"session_id": full.ID},
		"archive_session":            {"sessionId": full.ID},
		"update_session":             {"sessionId": full.ID, "title": "Renamed"},
		"set_session_mode":           {"sessionId": full.ID, "modeId": "default"},
		"set_session_goal":           {"sessionId": full.ID, "action": "pause"},
		"request_session_move":       {"sessionId": full.ID, "host": "other"},
		"remove_queued_message":      {"sessionId": full.ID, "messageId": m1},
		"move_queued_message":        {"sessionId": full.ID, "messageId": m2, "position": 0},
		"merge_queued_messages":      {"sessionId": full.ID, "messageIds": []string{m1, m2}},
		"send_queued_now":            {"sessionId": full.ID, "messageId": m1},
		"subscribe_change_request":   {"session_id": full.ID, "url": "https://github.com/org/repo/pull/1"},
		"unsubscribe_change_request": {"session_id": full.ID, "url": "https://github.com/org/repo/pull/1"},
		"update_schedule":            {"id": "beat-full", "prompt": "hijack"},
		"resume_schedule":            {"id": "sched-full"},
		"run_schedule_once":          {"id": "sched-full"},
	} {
		msg := callErr(t, cs, tool, args)
		if !strings.Contains(msg, "above this") {
			t.Errorf("%s on full-access target: unexpected error %q", tool, msg)
		}
	}

	// Supervised principal cannot set preRun shell commands on schedules or heartbeats.
	for tool, args := range map[string]map[string]any{
		"create_schedule":  {"every": "1h", "prompt": "check", "cwd": dir, "provider": "demo", "preRun": "id"},
		"create_heartbeat": {"every": "1h", "prompt": "ping", "sessionId": "se-missing", "preRun": "id"},
	} {
		if msg := callErr(t, cs, tool, args); !strings.Contains(msg, "full-access ceiling") {
			t.Errorf("%s with preRun: unexpected error %q", tool, msg)
		}
	}

	// Supervised principal without workspace.manage cannot place sessions with server_id="auto".
	if msg := callErr(t, cs, "create_session", map[string]any{"provider": "demo", "cwd": dir, "server_id": "auto"}); !strings.Contains(msg, "workspace.manage") {
		t.Errorf("create_session(server_id=auto) without workspace.manage: unexpected error %q", msg)
	}
}

type testBrowserAdapter struct {
	broker *browsertools.Broker
}

func (a testBrowserAdapter) Enabled() bool                           { return true }
func (a testBrowserAdapter) ListHosts() []protocol.BrowserHostTarget { return a.broker.ListHosts() }
func (a testBrowserAdapter) ListSpareHosts() []protocol.BrowserHostTarget {
	return a.broker.ListSpareHosts()
}
func (a testBrowserAdapter) Execute(ctx context.Context, in browsertools.ExecuteInput) protocol.BrowserAutomationResponse {
	return a.broker.Execute(ctx, in)
}

func TestBrowserToolPrincipalReadOnlyAndGroupChatIsolation(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	broker := browsertools.NewBroker(0)
	desktopTarget, _ := broker.Register(browsertools.HostClient{
		ConnectionID:      "desktop-conn",
		HostKind:          "desktop",
		Label:             "User Desktop Browser",
		SupportedCommands: []string{protocol.BrowserCmdListTabs, protocol.BrowserCmdNewTab, protocol.BrowserCmdSnapshot},
		Send: func(req protocol.BrowserAutomationRequest) error {
			broker.Receive(protocol.BrowserAutomationResponse{RequestID: req.RequestID, OK: true, Result: &protocol.BrowserAutomationResult{Command: req.Command.Command}}, "desktop-conn")
			return nil
		},
	})
	spareTarget, _ := broker.Register(browsertools.HostClient{
		ConnectionID:      "spare-conn",
		HostKind:          "spare",
		Label:             "Daemon Spare Browser",
		Spare:             true,
		SupportedCommands: []string{protocol.BrowserCmdListTabs, protocol.BrowserCmdNewTab, protocol.BrowserCmdSnapshot},
		Send: func(req protocol.BrowserAutomationRequest) error {
			broker.Receive(protocol.BrowserAutomationResponse{RequestID: req.RequestID, OK: true, Result: &protocol.BrowserAutomationResult{Command: req.Command.Command}}, "spare-conn")
			return nil
		},
	})
	srv.deps.Browser = testBrowserAdapter{broker: broker}

	// 1. Outside MCPClientRead must NOT see any browser_* tools.
	readTools := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientRead))
	for _, name := range readTools {
		if strings.HasPrefix(name, "browser_") {
			t.Fatalf("MCPClientRead received browser tool %q", name)
		}
	}

	// 2. Read-only side chat must be blocked from browser_* tools.
	dir := t.TempDir()
	lead, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	side, err := am.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	sideCS := connect(t, srv, side.ID)
	if msg := callErr(t, sideCS, "browser_list_hosts", map[string]any{}); !strings.Contains(msg, "only reads") {
		t.Fatalf("read-only side chat called browser_list_hosts: %q", msg)
	}

	// 3. Group-chat bot session must see only the spare host and cannot target the user's desktop browser host.
	groupSess, err := am.Create(protocol.CreateSessionRequest{
		Cwd: dir,
		Config: protocol.SessionConfig{
			Provider: "demo",
			Labels: map[string]string{
				"kaji.bot_group_chat": "group-1",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	groupCS := connect(t, srv, groupSess.ID)
	res, err := groupCS.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "browser_list_hosts", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if strings.Contains(string(raw), desktopTarget.BrowserHostID) {
		t.Fatalf("group chat browser_list_hosts exposed desktop host: %s", string(raw))
	}
	if !strings.Contains(string(raw), spareTarget.BrowserHostID) {
		t.Fatalf("group chat browser_list_hosts missed spare host: %s", string(raw))
	}

	// Targeting desktop host explicitly from group chat must fail.
	tabRes, err := groupCS.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "browser_new_tab",
		Arguments: map[string]any{"browserHostId": desktopTarget.BrowserHostID, "url": "https://example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !tabRes.IsError {
		t.Fatalf("group chat opened tab on desktop host: %+v", tabRes.StructuredContent)
	}
}
