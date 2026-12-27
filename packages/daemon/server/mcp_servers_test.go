//go:build !js

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSharedMcpServers(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "s3cret")
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	owner, err := dialAs(t, d, "s3cret", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	created, err := owner.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Servers"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace
	if ws.ProjectID == "" {
		t.Fatal("the workspace has no project")
	}

	const token = "docs-token-123"
	srv := mcp.NewServer(&mcp.Implementation{Name: "docs", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "find_page", Description: "Find a page"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer hs.Close()

	docs := protocol.SharedMcpServer{Name: "docs", Scope: protocol.SecretScopeDaemon, Config: protocol.McpServerConfig{URL: hs.URL, Headers: map[string]string{"Authorization": "Bearer ${DOCS_TOKEN}"}}}
	if res, err := owner.TestMcpServer(ctx, docs); err != nil || !strings.Contains(res.Error, "DOCS_TOKEN") {
		t.Fatalf("a missing secret is not named: %+v, %v", res, err)
	}
	if _, err := owner.SetSecret(ctx, protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "DOCS_TOKEN", Value: token}); err != nil {
		t.Fatal(err)
	}
	if res, err := owner.TestMcpServer(ctx, docs); err != nil || res.Error != "" || strings.Join(res.Tools, ",") != "find_page" || len(res.Details) != 1 || res.Details[0].Description != "Find a page" {
		t.Fatalf("test of a working server: %+v, %v", res, err)
	}
	saved, err := owner.SaveMcpServer(ctx, docs)
	if err != nil || saved.Config.Type != "http" {
		t.Fatalf("saved %+v, %v", saved, err)
	}
	if got := d.sharedMcpServers(ws.ID, "")["docs"].Headers["Authorization"]; got != "Bearer "+token {
		t.Fatalf("a session gets the header %q", got)
	}

	// The project's server of the same name replaces the daemon's, and a disabled one takes it away.
	project := protocol.SharedMcpServer{Name: "docs", Scope: protocol.SecretScopeProject, ScopeID: ws.ProjectID, Config: protocol.McpServerConfig{Command: "project-docs"}}
	if _, err := owner.SaveMcpServer(ctx, project); err != nil {
		t.Fatal(err)
	}
	if got := d.sharedMcpServers(ws.ID, "")["docs"].Command; got != "project-docs" {
		t.Errorf("the project's server does not win: %q", got)
	}
	project.Disabled = true
	if _, err := owner.SaveMcpServer(ctx, project); err != nil {
		t.Fatal(err)
	}
	if got, ok := d.sharedMcpServers(ws.ID, "")["docs"]; ok {
		t.Errorf("a server the project turned off still runs: %+v", got)
	}
	if res, err := owner.TestMcpServer(ctx, project); err != nil || res.Error == "" {
		t.Errorf("a command that does not exist passes the test: %+v, %v", res, err)
	}

	for name, bad := range map[string]protocol.SharedMcpServer{
		"the daemon's own name": {Name: "kaji", Scope: protocol.SecretScopeDaemon, Config: docs.Config},
		"no command or URL":     {Name: "docs", Scope: protocol.SecretScopeDaemon},
		"a workspace's":         {Name: "docs", Scope: protocol.SecretScopeWorkspace, ScopeID: ws.ID, Config: docs.Config},
		"an unknown project":    {Name: "docs", Scope: protocol.SecretScopeProject, ScopeID: "pr-gone", Config: docs.Config},
	} {
		if _, err := owner.SaveMcpServer(ctx, bad); err == nil {
			t.Errorf("saved %s", name)
		}
	}

	// A viewer sees which servers there are but no credential, and can neither change nor start one.
	inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead}})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	list, err := viewer.ListMcpServers(ctx, protocol.SecretScopeDaemon, "")
	if err != nil || len(list) != 1 {
		t.Fatalf("viewer's list: %+v, %v", list, err)
	}
	if v, ok := list[0].Config.Headers["Authorization"]; !ok || v != "" {
		t.Errorf("a viewer sees the header %q (there: %v)", v, ok)
	}
	bare := withoutMcpValues(protocol.McpServerConfig{Command: "docs", Args: []string{"--key", "k-1"}, URL: "https://user:pw@docs.example/mcp/k-1?key=k-1", Env: map[string]string{"KEY": "k-1"}})
	if bare.Command != "docs" || len(bare.Args) != 0 || bare.URL != "https://docs.example" || bare.Env["KEY"] != "" {
		t.Errorf("a viewer sees %+v", bare)
	}
	if _, err := viewer.SaveMcpServer(ctx, docs); err == nil {
		t.Error("a viewer saved a server")
	}
	if _, err := viewer.TestMcpServer(ctx, docs); err == nil {
		t.Error("a viewer started a server")
	}

	if ok, err := owner.DeleteMcpServer(ctx, protocol.SecretScopeDaemon, "", "docs"); err != nil || !ok {
		t.Errorf("delete: %v, %v", ok, err)
	}
	if err := owner.RemoveProject(ctx, ws.ProjectID); err != nil {
		t.Fatal(err)
	}
	if left, err := d.store.ListMcpServers(protocol.SecretScopeProject, ws.ProjectID); err != nil || len(left) != 0 {
		t.Errorf("the servers of a removed project stay: %+v, %v", left, err)
	}
}

// A session hears once that a shared server does not work for it, and again when that comes back after a turn without it.
func TestSessionHearsOfAnMcpServerWithoutItsSecret(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	srv := protocol.SharedMcpServer{Name: "docs", Scope: protocol.SecretScopeDaemon, Config: protocol.McpServerConfig{URL: "https://127.0.0.1:1/mcp", Headers: map[string]string{"Authorization": "Bearer ${DOCS_TOKEN}"}}}
	if saved, err := cl.SaveMcpServer(ctx, srv); err != nil || !strings.Contains(saved.Problem, "DOCS_TOKEN") {
		t.Fatalf("saved %+v, %v", saved, err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Docs", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil || created.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	id := created.Session.ID
	notices := func(text string) (n int) {
		t.Helper()
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: text}); err != nil {
			t.Fatal(err)
		}
		if res, err := cl.WaitForFinish(ctx, id, 30000); err != nil || res.TimedOut {
			t.Fatalf("wait: %+v, %v", res, err)
		}
		res, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: id, Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res.Rows {
			if r.Item.Type == protocol.TimelineNotification && strings.Contains(r.Item.Text, "MCP server docs") && strings.Contains(r.Item.Text, "DOCS_TOKEN") {
				n++
			}
		}
		return n
	}
	if a, b := notices("one"), notices("two"); a != 1 || b != 1 {
		t.Errorf("%d notices after a turn and %d after two, want one", a, b)
	}
	secret := protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "DOCS_TOKEN", Value: "docs-token-123"}
	if _, err := cl.SetSecret(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if n := notices("three"); n != 1 {
		t.Errorf("%d notices although the secret is there", n)
	}
	if list, err := cl.ListMcpServers(ctx, protocol.SecretScopeDaemon, ""); err != nil || len(list) != 1 || list[0].Problem != "" {
		t.Errorf("list %+v, %v", list, err)
	}
	if _, err := cl.DeleteSecret(ctx, protocol.SecretScopeDaemon, "", "DOCS_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if n := notices("four"); n != 2 {
		t.Errorf("%d notices after the secret is gone again, want a second", n)
	}
}
