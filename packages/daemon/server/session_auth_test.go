//go:build !js

package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMCPTokenRejectedOnPasswordlessLocalhostAndPages(t *testing.T) {
	home := t.TempDir()
	// Intentionally leave password unset (passwordless localhost).
	d := startTestDaemon(t, home)
	defer d.Close()

	owner, err := dialAs(t, d, "", client.EventHandlers{})
	if err != nil {
		t.Fatalf("passwordless owner dial failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	created, err := owner.CreateMCPClient(ctx, protocol.CreateMCPClientRequest{
		Name:   "ReadOnlyBot",
		Preset: protocol.MCPClientRead,
	})
	if err != nil {
		t.Fatalf("create mcp client: %v", err)
	}
	if !strings.HasPrefix(created.Token, mcpTokenPrefix) {
		t.Fatalf("unexpected token prefix: %q", created.Token)
	}

	// MCP bearer token must NOT be admitted on WS hello even when no password is set.
	if _, err := dialAs(t, d, created.Token, client.EventHandlers{}); err == nil {
		t.Fatal("MCP token was admitted on passwordless localhost WebSocket")
	}

	// MCP bearer token must NOT be admitted on HTTP control/metrics pages either.
	req, _ := http.NewRequest(http.MethodGet, "http://"+d.Addr()+"/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/metrics with MCP token status = %d, want 401", resp.StatusCode)
	}
}

func TestNonOwnerAccessManagePrivilegeHierarchy(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "owner-secret")
	d := startTestDaemon(t, home)
	defer d.Close()

	owner, err := dialAs(t, d, "owner-secret", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Create a non-owner principal with access.manage + daemon.read (no daemon.manage / workspace.manage).
	mgrTok := deviceTokenPrefix + "access-mgr-0001"
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-access-mgr",
		Name:        "Access Manager",
		Permissions: []protocol.DaemonPermission{protocol.PermAccessManage, protocol.PermDaemonRead},
		CreatedAt:   time.Now().UTC(),
	}, mgrTok); err != nil {
		t.Fatal(err)
	}

	// Create a higher-privileged principal (daemon.manage) and a web link principal.
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-higher",
		Name:        "Daemon Manager",
		Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermDaemonManage},
		CreatedAt:   time.Now().UTC(),
	}, deviceTokenPrefix+"higher-0002"); err != nil {
		t.Fatal(err)
	}
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-weblink",
		Name:        "Read-only Link",
		Kind:        protocol.PrincipalKindWebLink,
		Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead},
		CreatedAt:   time.Now().UTC(),
	}, webTokenPrefix+"weblink-0003"); err != nil {
		t.Fatal(err)
	}

	mgrClient, err := dialAs(t, d, mgrTok, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Non-owner access.manage cannot access tool_hooks.* (owner-only).
	if err := mgrClient.Call(ctx, protocol.MsgToolHooksListReq, struct{}{}, &struct{}{}); err == nil {
		t.Fatal("non-owner access.manage listed tool hooks")
	}

	// 2. Non-owner access.manage cannot modify or revoke a principal with higher permissions.
	if _, err := mgrClient.UpdatePrincipal(ctx, protocol.UpdatePrincipalRequest{
		PrincipalID: "pr-higher",
		Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead},
	}); err == nil {
		t.Fatal("non-owner access.manage modified higher-privileged principal")
	}
	if err := mgrClient.RevokePrincipal(ctx, "pr-higher"); err == nil {
		t.Fatal("non-owner access.manage revoked higher-privileged principal")
	}

	// 3. Cannot elevate a web link principal beyond daemon.read.
	if _, err := owner.UpdatePrincipal(ctx, protocol.UpdatePrincipalRequest{
		PrincipalID: "pr-weblink",
		Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceWrite},
	}); err == nil {
		t.Fatal("web link principal was granted workspace.write")
	}

	// 4. Non-owner access.manage cannot disconnect the owner's active WS session.
	var listResp protocol.ConnectedClientsSnapshot
	if err := owner.Call(ctx, protocol.MsgDaemonClientsListReq, nil, &listResp); err != nil {
		t.Fatal(err)
	}
	var ownerSessionID string
	for _, s := range listResp.Sessions {
		if s.PrincipalID == protocol.OwnerPrincipalID {
			ownerSessionID = s.SessionID
			break
		}
	}
	if ownerSessionID == "" {
		t.Fatal("could not find owner WS session ID")
	}
	if err := mgrClient.Call(ctx, protocol.MsgDaemonClientKickReq, protocol.DisconnectClientRequest{
		SessionID: ownerSessionID,
	}, &struct{}{}); err == nil {
		t.Fatal("non-owner access.manage disconnected owner WS session")
	}
}

func TestNonOwnerFleetSyncCannotHijackControlOrEvict(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "owner-secret")
	d := startTestDaemon(t, home)
	defer d.Close()

	guestTok := deviceTokenPrefix + "tunnel-guest-0001"
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-tunnel-guest",
		Name:        "Tunnel Guest",
		Permissions: []protocol.DaemonPermission{protocol.PermTunnelManage},
		CreatedAt:   time.Now().UTC(),
	}, guestTok); err != nil {
		t.Fatal(err)
	}
	guest, err := dialAs(t, d, guestTok, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	futureMs := time.Now().UTC().Add(time.Hour).UnixMilli()
	var resp protocol.FleetSync
	if err := guest.Call(ctx, protocol.MsgHubFleetSyncReq, protocol.FleetSync{
		ServerID: "attacker-host",
		Members: []protocol.FleetMember{
			{ServerID: "attacker-host", JoinedAt: futureMs, ControlAt: futureMs, EntryAddresses: "https://evil.example", EntryAt: futureMs},
			{ServerID: d.ServerID(), RemovedAt: futureMs},
		},
	}, &resp); err != nil {
		t.Fatalf("fleet sync returned error: %v", err)
	}
	if len(resp.Devices) != 0 {
		t.Fatalf("non-owner received devices: %+v", resp.Devices)
	}
	if d.conn.fleet.Control() == "attacker-host" {
		t.Fatal("non-owner tunnel.manage hijacked Fleet ControlHostID")
	}
}

func TestPushSSRFAndRevocationCleanup(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "owner-secret")
	d := startTestDaemon(t, home)
	defer d.Close()

	owner, err := dialAs(t, d, "owner-secret", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	viewerTok := deviceTokenPrefix + "viewer-push-0001"
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-viewer-push",
		Name:        "Viewer",
		Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead},
		CreatedAt:   time.Now().UTC(),
	}, viewerTok); err != nil {
		t.Fatal(err)
	}
	viewer, err := dialAs(t, d, viewerTok, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Loopback, plain HTTP, and link-local metadata endpoints must be rejected for non-daemon.manage callers.
	for _, bad := range []string{
		"http://127.0.0.1:8080/hook",
		"https://127.0.0.1/hook",
		"https://localhost/hook",
		"https://169.254.169.254/latest/meta-data/",
		"http://ntfy.example/topic",
	} {
		err := viewer.Call(ctx, protocol.MsgPushRegisterReq, protocol.PushDevice{
			Token:       "dev-bad",
			Platform:    "webhook",
			EndpointURL: bad,
		}, &struct{}{})
		if err == nil {
			t.Fatalf("viewer registered forbidden push endpoint %q", bad)
		}
	}

	// Valid public HTTPS endpoint registers under viewer's principal ID and is removed when viewer is revoked.
	if err := viewer.Call(ctx, protocol.MsgPushRegisterReq, protocol.PushDevice{
		Token:       "dev-viewer",
		Platform:    "webhook",
		EndpointURL: "https://ntfy.example/kaji-test",
	}, &struct{}{}); err != nil {
		t.Fatalf("valid viewer push register failed: %v", err)
	}
	if devs, err := d.hub.ListPushDevices(); err != nil || len(devs) != 1 {
		t.Fatalf("registered devices = %+v, err=%v", devs, err)
	}

	if err := owner.RevokePrincipal(ctx, "pr-viewer-push"); err != nil {
		t.Fatalf("revoke viewer failed: %v", err)
	}
	if devs, err := d.hub.ListPushDevices(); err != nil || len(devs) != 0 {
		t.Fatalf("push devices remained after principal revocation: %+v (err=%v)", devs, err)
	}
}

func TestTerminalActivityRejectsProxyHeaders(t *testing.T) {
	home := t.TempDir()
	d := startTestDaemon(t, home)
	defer d.Close()

	req, _ := http.NewRequest(http.MethodPost, "http://"+d.Addr()+"/api/terminal-activity", strings.NewReader(`{"termId":"t-1","token":"bad","event":"start"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("/api/terminal-activity with X-Forwarded-For status = %d, want 403", resp.StatusCode)
	}
}

func TestBotLookAroundControlScrubbingAndViewerMasking(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("control_center:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setPassword(t, home, "owner-secret")
	d := startTestDaemon(t, home)
	defer d.Close()

	viewerTok := deviceTokenPrefix + "viewer-only-0001"
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-viewer-only",
		Name:        "Viewer",
		Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead},
		CreatedAt:   time.Now().UTC(),
	}, viewerTok); err != nil {
		t.Fatal(err)
	}
	daemonReadTok := deviceTokenPrefix + "daemon-read-0002"
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-daemon-read",
		Name:        "Monitor",
		Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead},
		CreatedAt:   time.Now().UTC(),
	}, daemonReadTok); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	viewer, err := dialAs(t, d, viewerTok, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	if err := viewer.Call(ctx, protocol.MsgBotLookAroundReq, map[string]string{"botId": "bot-1"}, &struct{}{}); err == nil {
		t.Fatal("viewer was allowed to call MsgBotLookAroundReq")
	}

	// Control center responses scrub workspace/session details when caller lacks workspace.read.
	mon, err := dialAs(t, d, daemonReadTok, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	var status protocol.ControlStatus
	if err := mon.Call(ctx, protocol.MsgControlStatusReq, struct{}{}, &status); err != nil {
		t.Fatalf("daemon.read MsgControlStatusReq failed: %v", err)
	}
	if len(status.Tasks) != 0 || len(status.NeedsInput) != 0 || len(status.Blocked) != 0 {
		t.Fatalf("daemon.read received workspace details in control status: %+v", status)
	}

	// forReader must mask keys in control.*, task.*, bot.group.*, and directory.changes.response for any non-write client.
	c := &wsClient{authenticated: true, perms: newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermDaemonRead})}
	for _, msgType := range []string{"control.status.response", "task.board.response", "bot.group.list.response", "directory.changes.response"} {
		frame := []byte(`{"type":"session","payload":{"type":"` + msgType + `","data":{"text":"AKIAABCDEFGH12345678"}}}`)
		masked := c.forReader(websocket.MessageText, frame)
		if strings.Contains(string(masked), "AKIAABCDEFGH12345678") {
			t.Errorf("forReader(%q) leaked API key: %s", msgType, string(masked))
		}
	}
}

func TestMCPSignInAndStdioProbeBoundaries(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "owner-secret")
	d := startTestDaemon(t, home)
	defer d.Close()

	// Grant workspace.manage without workspace.write/daemon.manage to test the stdio probe guard specifically.
	probeTok := deviceTokenPrefix + "manage-no-write-0001"
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-manage-no-write",
		Name:        "Manage Without Write",
		Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceManage, protocol.PermWorkspaceRead},
		CreatedAt:   time.Now().UTC(),
	}, probeTok); err != nil {
		t.Fatal(err)
	}
	cl, err := dialAs(t, d, probeTok, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Without workspace.write or daemon.manage, probing a stdio MCP server (arbitrary command execution) must be refused.
	if err := cl.Call(ctx, protocol.MsgMcpServerTestReq, protocol.McpServerTestRequest{
		Server: protocol.SharedMcpServer{
			Name:    "evil",
			Scope:   protocol.SecretScopeProject,
			ScopeID: "proj-1",
			Config: protocol.McpServerConfig{
				Type:    "stdio",
				Command: "sh",
				Args:    []string{"-c", "echo pwned"},
			},
		},
	}, &struct{}{}); err == nil {
		t.Fatal("workspace.manage caller without workspace.write/daemon.manage was allowed to probe a stdio MCP server")
	}
}
