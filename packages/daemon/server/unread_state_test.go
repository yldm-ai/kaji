//go:build !js

package server

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func execIn(t *testing.T, home, query string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "kaji.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := db.Exec(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("%d rows for %s", n, query)
	}
}

// A task whose record does not parse may have a session: its key starts no second one by itself. The other tasks are not affected.
func TestAControlTaskThatCannotBeReadStartsNothing(t *testing.T) {
	d, cl, _ := startControlCenter(t, "")
	whole, broken := taskRequest(t, "PROJ-1", "demo"), taskRequest(t, "PROJ-2", "demo")
	first, err := cl.RegisterControlTask(t.Context(), whole)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RegisterControlTask(t.Context(), broken); err != nil {
		t.Fatal(err)
	}
	home := d.cfgMgr.HomeDir()
	d.Close()
	execIn(t, home, `UPDATE control_tasks SET data = ? WHERE key = 'PROJ-2'`, damagedRecord)

	d = startMockDaemon(t, home, "127.0.0.1:0")
	cl = dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if again, err := cl.RegisterControlTask(t.Context(), whole); err != nil || !again.Existing || again.Task.SessionID != first.Task.SessionID {
		t.Errorf("a task beside the unreadable one: %+v, %v", again, err)
	}
	if res, err := cl.RegisterControlTask(t.Context(), broken); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("the unreadable task: %+v, %v", res, err)
	}
	if n := len(d.sessions.List("", true)); n != 2 {
		t.Errorf("%d sessions, want the two from before", n)
	}
	broken.Override = true
	if res, err := cl.RegisterControlTask(t.Context(), broken); err != nil || res.Existing {
		t.Errorf("override: %+v, %v", res, err)
	}
}

// The record of a dispatch that does not parse is not replaced by one that knows nothing of it.
func TestATaskRecordThatCannotBeReadIsKept(t *testing.T) {
	home := t.TempDir()
	d, _, _ := startAt(t, home)
	const id = "tk-dispatched"
	if err := d.store.SaveTaskRecord(protocol.TaskRecord{ID: id, ServerID: d.cfgMgr.ServerID(), Key: "PROJ-1", Status: protocol.TaskQueued, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	// A daemon that runs has the records in memory and would not see the damage.
	d.Close()
	execIn(t, home, `UPDATE task_records SET data = ? WHERE id = ?`, damagedRecord, id)
	d, cl, ctx := startAt(t, home)
	made, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: "demo", Labels: map[string]string{protocol.LabelTaskID: id}}, InitialPrompt: "hello"})
	if err != nil || made.Session == nil {
		t.Fatal(err)
	}
	d.tasks.record(made.Session.ID, taskChange{}, false)
	if r, ok, err := d.store.TaskRecord(d.cfgMgr.ServerID(), id); err == nil {
		t.Errorf("the record was replaced: %+v, %v", r, ok)
	}
}

// Removing a project ends the sign-ins of its MCP servers, also of one whose settings do not parse: a project added again has the same ID.
func TestRemovingAProjectEndsTheSignInOfAServerThatCannotBeRead(t *testing.T) {
	home := t.TempDir()
	d, cl, ctx := startAt(t, home)
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := cl.SaveMcpServer(ctx, protocol.SharedMcpServer{Name: "docs", Scope: protocol.SecretScopeProject, ScopeID: project.ID, Config: protocol.McpServerConfig{Type: "http", URL: "https://127.0.0.1:1/mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.keepMcpGrant(srv, &mcpGrant{URL: srv.Config.URL}); err != nil {
		t.Fatal(err)
	}
	d.Close()
	execIn(t, home, `UPDATE mcp_servers SET config = '{"type":7}' WHERE name = 'docs'`)
	d, cl, ctx = startAt(t, home)
	if err := cl.RemoveProject(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, kept, err := d.secrets.GetInternal(mcpGrantKey(srv)); kept || err != nil {
		t.Errorf("the sign-in stays: %v, %v", kept, err)
	}
}

// One damaged server leaves the others in the list. What a project says of a server of the daemon still counts when its settings are damaged: the daemon's runs in its place neither turned off nor replaced.
func TestADamagedMcpServerLeavesTheOthers(t *testing.T) {
	home := t.TempDir()
	d, cl, ctx := startAt(t, home)
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, srv := range []protocol.SharedMcpServer{{Name: "docs"}, {Name: "bad"}, {Name: "search"}, {Name: "search", Scope: protocol.SecretScopeProject, ScopeID: ws.Workspace.ProjectID, Disabled: true}} {
		if srv.Scope == "" {
			srv.Scope = protocol.SecretScopeDaemon
		}
		srv.Config = protocol.McpServerConfig{Command: "serve"}
		if _, err := cl.SaveMcpServer(ctx, srv); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()
	execIn(t, home, `UPDATE mcp_servers SET config = '{"ty' WHERE name = 'bad'`)
	execIn(t, home, `UPDATE mcp_servers SET config = '{"ty' WHERE name = 'search' AND scope = 'project'`)
	d, cl, ctx = startAt(t, home)
	list, err := cl.ListMcpServers(ctx, protocol.SecretScopeDaemon, "")
	if err != nil || len(list) != 2 || list[0].Name != "docs" || list[1].Name != "search" {
		t.Errorf("list = %+v, %v", list, err)
	}
	if got := d.sharedMcpServers(ws.Workspace.ID, ""); len(got) != 1 || got["docs"].Command != "serve" {
		t.Errorf("a session gets %+v", got)
	}
	if _, err := d.savedMcpServer(protocol.SecretScopeDaemon, "", "bad"); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("the damaged server: %v", err)
	}
	if ok, err := cl.DeleteMcpServer(ctx, protocol.SecretScopeDaemon, "", "bad"); err != nil || !ok {
		t.Errorf("remove the damaged server: %v, %v", ok, err)
	}
}

// A pull request whose link is damaged may be open, so the session that opened it is not over, and a mention does not replace what the link said.
func TestADamagedPullRequestLinkKeepsTheSession(t *testing.T) {
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	const pull = "https://github.com/acme/app/pull/"
	a, whole := finishedIn(t, d, t.TempDir()), finishedIn(t, d, t.TempDir())
	linkPR(t, d, a.ID, pull+"6", "merged", "")
	linkPR(t, d, a.ID, pull+"7", "open", "")
	linkPR(t, d, whole.ID, pull+"8", "merged", "")
	d.Close()
	execIn(t, home, `UPDATE session_pr_refs SET data = '{"se' WHERE url = ?`, pull+"7")
	d = startMockDaemon(t, home, "127.0.0.1:0")
	if refs, err := d.store.ListSessionPRRefs(""); err != nil || len(refs) != 2 {
		t.Errorf("links = %+v, %v", refs, err)
	}
	if got := d.workMerged(a); got != nil {
		t.Errorf("the work counts as merged: %+v", got)
	}
	if got := d.workMerged(whole); len(got) != 1 {
		t.Errorf("the work of the other session: %+v", got)
	}
	ref, _ := protocol.ParseChangeRequestURL(pull + "7")
	d.cr.linkChangeRequests(a.ID, []session.ChangeRequestMention{{Ref: ref}})
	if bad, err := d.store.UnreadableSessionPRRefs(a.ID); err != nil || len(bad) != 1 {
		t.Errorf("a mention replaced the damaged link: %q, %v", bad, err)
	}
}
