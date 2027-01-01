//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDuplicateHelloClosesConnectionWithPolicyViolation(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "s3cret")
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	owner, err := dialAs(t, d, "s3cret", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Label: "Viewer", Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}

	// Connect raw WebSocket, authenticate as viewer, then send a second hello carrying the owner password.
	conn, _, err := websocket.Dial(ctx, d.WSURL(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	firstHello, _ := json.Marshal(protocol.Envelope{
		Type:            protocol.EnvelopeHello,
		ProtocolVersion: protocol.ProtocolVersion,
		AuthToken:       inv.Offer.AuthToken,
		ClientType:      protocol.ClientMobile,
	})
	if err := conn.Write(ctx, websocket.MessageText, firstHello); err != nil {
		t.Fatal(err)
	}
	_, firstData, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("first hello_ack read failed: %v", err)
	}
	if !strings.Contains(string(firstData), `"server_info"`) {
		t.Fatalf("first hello did not authenticate: %s", string(firstData))
	}

	secondHello, _ := json.Marshal(protocol.Envelope{
		Type:            protocol.EnvelopeHello,
		ProtocolVersion: protocol.ProtocolVersion,
		AuthToken:       "s3cret",
		ClientType:      protocol.ClientDesktop,
	})
	if err := conn.Write(ctx, websocket.MessageText, secondHello); err != nil {
		t.Fatal(err)
	}

	// Subsequent reads must see connection closure (StatusPolicyViolation), never a second hello_ack.
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if status := websocket.CloseStatus(err); status != websocket.StatusPolicyViolation {
				t.Fatalf("duplicate hello closed with %v, want StatusPolicyViolation", status)
			}
			return
		}
		var env protocol.Envelope
		if json.Unmarshal(data, &env) == nil && env.Type == protocol.EnvelopeHello {
			t.Fatalf("duplicate hello was accepted: %s", data)
		}
	}
}

func TestViaOwnerLinkRequiresOwnerPermissionAndViaLinkPreventsLoops(t *testing.T) {
	opPerms, _ := protocol.PresetPermissions(protocol.PresetOperator)
	spoofed := &wsClient{}
	spoofed.applyAdmission(admission{
		principalID: "pr-op",
		permissions: opPerms,
	}, protocol.Envelope{
		ClientType: protocol.ClientCLI,
		ClientInfo: &protocol.HelloClientInfo{Name: "Kaji host link"},
	})
	if spoofed.viaOwnerLink() {
		t.Fatal("non-owner client spoofing Kaji host link must not satisfy viaOwnerLink()")
	}
	if !spoofed.viaLink() {
		t.Fatal("non-owner daemon host link must still satisfy viaLink() to prevent askControl loops")
	}

	realLink := &wsClient{}
	realLink.applyAdmission(ownerAdmission(), protocol.Envelope{
		ClientType: protocol.ClientCLI,
		ClientInfo: &protocol.HelloClientInfo{Name: "Kaji host link"},
	})
	if !realLink.viaOwnerLink() || !realLink.viaLink() {
		t.Fatal("owner host link must satisfy both viaOwnerLink() and viaLink()")
	}
}

func TestHookEventAllowedFiltersAuthAndDaemonEvents(t *testing.T) {
	viewerPerms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	viewer := newSessionPermissions(viewerPerms)
	workspaceOnly := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead})
	owner := newSessionPermissions(protocol.AllDaemonPermissions)

	if hookEventAllowed(viewer, "auth.principal.revoked") {
		t.Fatal("viewer must not receive auth.* hook events")
	}
	if hookEventAllowed(workspaceOnly, "daemon.started") {
		t.Fatal("workspace-only principal must not receive daemon.* hook events")
	}
	if hookEventAllowed(workspaceOnly, "host.online") {
		t.Fatal("workspace-only principal must not receive host.* hook events")
	}
	if !hookEventAllowed(workspaceOnly, protocol.HookSessionState) {
		t.Fatal("principal with workspace.read should receive session.* hook events")
	}
	if !hookEventAllowed(viewer, "daemon.started") {
		t.Fatal("viewer with daemon.read should receive daemon.* hook events")
	}
	if !hookEventAllowed(owner, "auth.principal.revoked") || !hookEventAllowed(owner, "daemon.started") {
		t.Fatal("owner must receive auth.* and daemon.* hook events")
	}
	var none sessionPermissions
	if hookEventAllowed(none, protocol.HookSessionState) {
		t.Fatal("unauthenticated client must not receive any hook events")
	}
}

func TestCORSNeverCombinesWildcardWithCredentials(t *testing.T) {
	d := startMCPAccessDaemon(t)
	h := d.securityMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodOptions, "http://"+d.Addr()+"/api/ping", nil)
	req.Host = d.Addr()
	req.Header.Set("Origin", "*")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	origin := rec.Header().Get("Access-Control-Allow-Origin")
	creds := rec.Header().Get("Access-Control-Allow-Credentials")
	if origin == "*" && creds == "true" {
		t.Fatalf("CORS emitted wildcard origin with Allow-Credentials: true")
	}
}

func TestProxyForwardingHeadersDefeatLocalRequest(t *testing.T) {
	for _, hdr := range []struct{ k, v string }{
		{"Via", "1.1 proxy"},
		{"X-Forwarded-Proto", "https"},
		{"True-Client-Ip", "203.0.113.5"},
		{"Fastly-Client-Ip", "203.0.113.5"},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:6767/api/terminal/activity", nil)
		req.RemoteAddr = "127.0.0.1:54321"
		req.Host = "127.0.0.1:6767"
		req.Header.Set(hdr.k, hdr.v)
		if isLocalRequest(req) {
			t.Errorf("header %s=%q must mark request as non-local", hdr.k, hdr.v)
		}
	}

	d := startMCPAccessDaemon(t)
	req, _ := http.NewRequest(http.MethodPost, "http://"+d.Addr()+terminalActivityPath, strings.NewReader(`{"terminalId":"t1"}`))
	req.Header.Set("Via", "1.1 reverse-proxy")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("%s with Via header returned %d, want 403", terminalActivityPath, resp.StatusCode)
	}
}

func TestAccessLogRecordsMCPClientAndControlLinkCreation(t *testing.T) {
	d := startMCPAccessDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	if _, err := cl.CreateMCPClient(ctx, protocol.CreateMCPClientRequest{Name: "AuditBot", Preset: protocol.MCPClientRead}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateControlLink(ctx, protocol.CreateControlLinkRequest{Name: "AuditLink"}); err != nil {
		t.Fatal(err)
	}

	entries, err := d.store.ListAccessLog(protocol.AccessLogRequest{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var actions []protocol.AccessAction
	for _, e := range entries {
		actions = append(actions, e.Action)
	}
	if !slices.Contains(actions, protocol.AccessPaired) {
		t.Fatalf("access log missing principal creation for MCP client / control link: %+v", actions)
	}
	count := 0
	for _, a := range actions {
		if a == protocol.AccessPaired {
			count++
		}
	}
	if count < 2 {
		t.Fatalf("expected at least 2 AccessPaired entries (MCP client + control link), got %d: %+v", count, entries)
	}
}

func TestHostsForStripsHTTPQueryStringsForNonManagers(t *testing.T) {
	viewerPerms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	viewer := newSessionPermissions(viewerPerms)

	sanitized := hostsFor(viewer, []protocol.ConnectedHost{
		{
			ID:        "h1",
			Name:      "remote",
			URL:       "https://user:pass@remote.example:8443/ws?token=secret123",
			AuthToken: "secret-tok",
		},
	})
	if len(sanitized) != 1 {
		t.Fatalf("got %d hosts", len(sanitized))
	}
	if sanitized[0].AuthToken != "" {
		t.Fatalf("AuthToken leaked: %q", sanitized[0].AuthToken)
	}
	if strings.Contains(sanitized[0].URL, "secret123") || strings.Contains(sanitized[0].URL, "pass") {
		t.Fatalf("HTTP URL credentials/query leaked: %q", sanitized[0].URL)
	}
}

func TestRevokingWorkspaceReadEndsTaskAndMirrorWatches(t *testing.T) {
	d := startMCPAccessDaemon(t)
	viewerPerms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	c := &wsClient{id: "c-watch", perms: newSessionPermissions(viewerPerms)}

	// Register client as task watcher and workspace mirror watcher.
	d.tasks.mu.Lock()
	d.tasks.watchers[c] = struct{}{}
	d.tasks.boardWatchers[c] = struct{}{}
	d.tasks.mu.Unlock()

	d.mirrorSrc.mu.Lock()
	if d.mirrorSrc.subs == nil {
		d.mirrorSrc.subs = make(map[string]*mirrorSourceSub)
	}
	d.mirrorSrc.subs["ws-1"] = &mirrorSourceSub{clients: map[*wsClient]struct{}{c: {}}}
	d.mirrorSrc.mu.Unlock()

	// Revoke all permissions and run endUngranted.
	c.perms = newSessionPermissions(nil)
	d.endUngranted(c)

	d.tasks.mu.Lock()
	_, inWatchers := d.tasks.watchers[c]
	_, inBoards := d.tasks.boardWatchers[c]
	d.tasks.mu.Unlock()
	if inWatchers || inBoards {
		t.Fatalf("endUngranted left task watchers attached: watchers=%v boards=%v", inWatchers, inBoards)
	}

	d.mirrorSrc.mu.Lock()
	sub := d.mirrorSrc.subs["ws-1"]
	var inMirror bool
	if sub != nil {
		_, inMirror = sub.clients[c]
	}
	d.mirrorSrc.mu.Unlock()
	if inMirror {
		t.Fatal("endUngranted left workspace mirror subscription attached")
	}
}
