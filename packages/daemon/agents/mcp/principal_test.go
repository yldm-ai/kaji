//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func presetPrincipal(t *testing.T, preset protocol.MCPClientPreset) protocol.AccessPrincipal {
	t.Helper()
	perms, maxMode, err := protocol.MCPClientPresetGrant(preset)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.AccessPrincipal{ID: "pr-" + string(preset), Name: string(preset), Permissions: perms, Kind: protocol.PrincipalKindMCPClient, MaxSessionMode: maxMode}
}

func connectPrincipal(t *testing.T, srv *Server, p protocol.AccessPrincipal) *sdkmcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := srv.PrincipalSessionServer(p).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func callErr(t *testing.T, cs *sdkmcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		t.Fatalf("%s should fail", name)
	}
	return res.Content[0].(*sdkmcp.TextContent).Text
}

func TestEveryToolIsClassifiedForPrincipals(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	for _, name := range srv.ToolNames("") {
		if _, ok := toolPermissions[name]; !ok {
			t.Errorf("tool %s has no principal permission; classify it in toolPermissions", name)
		}
	}
}

func TestPrincipalToolFilteringPerPreset(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	read := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientRead))
	for _, want := range []string{"list_sessions", "get_session_status", "get_session_activity", "list_workspaces", "list_schedules", "git_status", "search_chats"} {
		if !slices.Contains(read, want) {
			t.Fatalf("read preset lacks %s: %v", want, read)
		}
	}
	for _, gone := range []string{"create_session", "send_session_prompt", "respond_to_permission", "create_schedule", "send_terminal_keys", "kill_session"} {
		if slices.Contains(read, gone) {
			t.Fatalf("read preset must not list %s", gone)
		}
	}

	supervised := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientSupervised))
	for _, want := range []string{"list_sessions", "create_session", "send_session_prompt", "send_session_message", "wait_for_session", "stop_session", "respond_to_permission"} {
		if !slices.Contains(supervised, want) {
			t.Fatalf("supervised preset lacks %s: %v", want, supervised)
		}
	}
	for _, gone := range []string{"create_schedule", "create_heartbeat", "run_workflow", "kill_session", "create_workspace", "send_terminal_keys"} {
		if slices.Contains(supervised, gone) {
			t.Fatalf("supervised preset must not list %s", gone)
		}
	}

	full := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientFull))
	for _, want := range []string{"create_schedule", "create_heartbeat", "run_workflow", "kill_session", "create_workspace", "send_terminal_keys"} {
		if !slices.Contains(full, want) {
			t.Fatalf("full preset lacks %s: %v", want, full)
		}
	}
}

func TestPrincipalSessionModeCeiling(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))

	var created sessionSummary
	call(t, cs, "create_session", map[string]any{"provider": "demo", "cwd": dir, "modeId": "full-access", "initialPrompt": "hi"}, &created)
	if created.Mode != protocol.SessionModeDefault {
		t.Fatalf("full-access should clamp to default for a supervised client, got %q", created.Mode)
	}
	waitSettled(t, am, created.SessionID)

	var mode map[string]any
	call(t, cs, "set_session_mode", map[string]any{"sessionId": created.SessionID, "modeId": "bypassPermissions"}, &mode)
	if mode["newMode"] != protocol.SessionModeDefault {
		t.Fatalf("provider approval-skipping modes clamp too: %v", mode)
	}
	call(t, cs, "set_session_mode", map[string]any{"sessionId": created.SessionID, "modeId": "plan"}, &mode)
	if mode["newMode"] != protocol.SessionModePlan {
		t.Fatalf("modes below the ceiling pass through: %v", mode)
	}

	// An approval-skipping session someone else started cannot be steered by a supervised client.
	owned, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeFullAccess}})
	if err != nil {
		t.Fatal(err)
	}
	if msg := callErr(t, cs, "send_session_prompt", map[string]any{"sessionId": owned.ID, "prompt": "rm -rf"}); !strings.Contains(msg, "above this client's maximum") {
		t.Fatalf("unexpected error: %s", msg)
	}
	if msg := callErr(t, cs, "set_session_goal", map[string]any{"sessionId": owned.ID, "objective": "rm -rf"}); !strings.Contains(msg, "above this client's maximum") {
		t.Fatalf("unexpected goal error: %s", msg)
	}

	full := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	call(t, full, "create_session", map[string]any{"provider": "demo", "cwd": dir, "modeId": "full-access"}, &created)
	if created.Mode != protocol.SessionModeFullAccess {
		t.Fatalf("a full access client keeps full-access, got %q", created.Mode)
	}
	waitSettled(t, am, created.SessionID)
}

func TestPrincipalCallerOnlyDefaults(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	msg := callErr(t, cs, "create_heartbeat", map[string]any{"prompt": "check in", "every": "1h"})
	if !strings.Contains(msg, "only available to sessions running inside Kaji") {
		t.Fatalf("unexpected error: %s", msg)
	}
}

func TestPrincipalRecheckedOnEveryCall(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	p := presetPrincipal(t, protocol.MCPClientSupervised)
	live := p
	revoked := false
	srv.deps.Principal = func(id string) (protocol.AccessPrincipal, bool) {
		if revoked || id != p.ID {
			return protocol.AccessPrincipal{}, false
		}
		return live, true
	}
	cs := connectPrincipal(t, srv, p)
	call(t, cs, "list_sessions", map[string]any{}, nil)

	// Narrowing the grant to read only takes effect for the open session.
	live.Permissions = []protocol.DaemonPermission{protocol.PermWorkspaceRead}
	if msg := callErr(t, cs, "create_session", map[string]any{"provider": "demo", "cwd": t.TempDir()}); !strings.Contains(msg, "permission denied") {
		t.Fatalf("unexpected error: %s", msg)
	}
	revoked = true
	if msg := callErr(t, cs, "list_sessions", map[string]any{}); !strings.Contains(msg, "revoked") {
		t.Fatalf("unexpected error: %s", msg)
	}
}

// TestReadOnlyPrincipalNamesOnlyReadableDirectories calls every tool a read-only client gets that takes a path, so a tool added later fails here unless checkReadDir covers its argument.
func TestReadOnlyPrincipalNamesOnlyReadableDirectories(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	refused := errors.New("directory refused")
	srv.deps.ReadDir = func(context.Context, string) error { return refused }
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientRead))
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Matched against recorded timelines, never read from disk.
	recorded := map[string]string{"find_sessions": "path"}
	checked := 0
	for _, tool := range tools.Tools {
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Type any `json:"type"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for name := range schema.Properties {
			namesPath := slices.ContainsFunc([]string{"cwd", "dir", "directory", "path", "paths", "root", "folder"}, func(s string) bool { return strings.HasSuffix(strings.ToLower(name), s) })
			if !namesPath || recorded[tool.Name] == name {
				continue
			}
			args := map[string]any{}
			for _, req := range schema.Required {
				switch schema.Properties[req].Type {
				case "integer", "number":
					args[req] = 1
				default:
					args[req] = "x"
				}
			}
			args[name] = t.TempDir()
			if msg := callErr(t, cs, tool.Name, args); !strings.Contains(msg, refused.Error()) {
				t.Errorf("%s.%s is not checked for a read-only client: %s", tool.Name, name, msg)
			}
			checked++
		}
	}
	if checked < 3 {
		t.Fatalf("only %d path arguments found; git_status, pull_request_read and ci_logs take one", checked)
	}
}

// farSessions is a connected host whose only session runs in mode.
type farSessions struct {
	RemoteHosts
	mode     string
	err      error
	messages []string
}

func (f *farSessions) IsLocal(id string) bool                                     { return id == "" }
func (f *farSessions) ListHosts() ([]protocol.ConnectedHost, error)               { return nil, nil }
func (f *farSessions) AllHosts(context.Context) ([]protocol.ConnectedHost, error) { return nil, nil }
func (f *farSessions) Call(_ context.Context, _, msg string, req, out any) error {
	switch msg {
	case protocol.MsgFetchSessionReq:
		*out.(*protocol.SessionSnapshot) = protocol.SessionSnapshot{ID: "se-far", Mode: f.mode}
		return f.err
	case protocol.MsgSendSessionMsgReq:
		f.messages = append(f.messages, req.(protocol.SendSessionMessageRequest).Text)
	}
	return nil
}

func TestPrincipalSessionModeCeilingOnAnotherHost(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	far := &farSessions{}
	srv.SetRemoteHosts(far)
	supervised, full := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised)), connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	message := map[string]any{"server_id": "srv-far", "session_id": "se-far", "text": "go on"}

	far.mode = protocol.SessionModeFullAccess
	if msg := callErr(t, supervised, "send_session_message", message); !strings.Contains(msg, "above this client's maximum") || len(far.messages) != 0 {
		t.Fatalf("%s, sent %q", msg, far.messages)
	}
	// A session nobody can look at is not written to.
	far.mode, far.err = protocol.SessionModeDefault, errors.New("the host is offline")
	if msg := callErr(t, supervised, "send_session_message", message); !strings.Contains(msg, "the host is offline") || len(far.messages) != 0 {
		t.Fatalf("%s, sent %q", msg, far.messages)
	}
	far.err = nil
	call(t, supervised, "send_session_message", message, nil)
	far.mode = protocol.SessionModeFullAccess
	call(t, full, "send_session_message", message, nil)
	if len(far.messages) != 2 {
		t.Fatalf("sent %q", far.messages)
	}
}

// Text reaches a session also through a message that already waits for it, the answer to its question, a heartbeat and the instructions of a compaction. All are held to the client's maximum mode like a prompt.
func TestPrincipalSessionModeCeilingCoversWaitingWork(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	client := presetPrincipal(t, protocol.MCPClientSupervised)
	client.Permissions = append(slices.Clone(client.Permissions), protocol.PermAutomationManage)
	cs := connectPrincipal(t, srv, client)
	for _, tc := range []struct {
		mode    string
		refused bool
	}{{protocol.SessionModeFullAccess, true}, {protocol.SessionModeDefault, false}} {
		parent, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: tc.mode}})
		if err != nil {
			t.Fatal(err)
		}
		owned, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, CallerSessionID: parent.ID, Config: protocol.SessionConfig{Provider: "demo", Mode: tc.mode}})
		if err != nil {
			t.Fatal(err)
		}
		question, err := am.AskParent(owned.ID, "Which branch?")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := am.Deliver(protocol.SendSessionMessageRequest{SessionID: owned.ID, Text: "hang forever"}); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = am.Abort(owned.ID) }()
		waiting, err := am.Deliver(protocol.SendSessionMessageRequest{SessionID: owned.ID, Text: "run the tests"})
		if err != nil || len(waiting.Session.QueuedMessages) != 1 {
			t.Fatalf("queued = %+v, err = %v", waiting, err)
		}

		for tool, args := range map[string]map[string]any{
			"update_queued_message": {"sessionId": owned.ID, "messageId": waiting.Session.QueuedMessages[0].ID, "text": "something else"},
			"reply":                 {"questionId": question.ID, "answer": "main"},
			"create_heartbeat":      {"sessionId": owned.ID, "every": "1h", "prompt": "check in"},
			"compact_session":       {"sessionId": owned.ID, "instructions": "keep the open tasks"},
		} {
			if !tc.refused {
				call(t, cs, tool, args, nil)
			} else if msg := callErr(t, cs, tool, args); !strings.Contains(msg, "above this client's maximum") {
				t.Fatalf("%s: unexpected error: %s", tool, msg)
			}
		}
		if tc.refused {
			if snap, _ := am.Get(owned.ID); len(snap.QueuedMessages) != 1 || snap.QueuedMessages[0].Text != "run the tests" {
				t.Fatalf("the waiting message was changed: %+v", snap.QueuedMessages)
			}
			if _, open := am.OpenParentQuestion(owned.ID); !open {
				t.Fatal("the question was answered")
			}
		}
	}
}

// TestGoalWithACheckIsTheUsers keeps an agent from getting rid of the check that holds it to its goal.
func TestGoalWithACheckIsTheUsers(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	ag, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := am.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Ship", Check: "make test", MaxTurns: 1}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"", "set", "resume", "clear"} {
		if msg := callErr(t, cs, "set_session_goal", map[string]any{"sessionId": ag.ID, "action": action, "objective": "Rest"}); !strings.Contains(msg, "only the user can") {
			t.Errorf("%q: %s", action, msg)
		}
	}
	call(t, cs, "set_session_goal", map[string]any{"sessionId": ag.ID, "action": "pause"}, &sessionSummary{})
	if snap, _ := am.Get(ag.ID); snap.Goal == nil || snap.Goal.Check != "make test" || snap.Goal.Objective != "Ship" {
		t.Fatalf("goal %+v", snap.Goal)
	}
}
