//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// listedHosts are three hosts: one with many sessions that hold much, one that is known only to the control computer, and one that does not answer.
type listedHosts struct {
	sessions map[string][]protocol.SessionSnapshot
}

func (h listedHosts) IsLocal(id string) bool { return id == "" }
func (h listedHosts) ListHosts() ([]protocol.ConnectedHost, error) {
	return []protocol.ConnectedHost{{ID: "h1", ServerID: "kaji-1", Name: "one", Status: "online"}, {ID: "h3", ServerID: "kaji-3", Name: "three", Status: "online"}, {ID: "h4", ServerID: "kaji-4", Name: "four", Status: "offline"}}, nil
}
func (h listedHosts) AllHosts(ctx context.Context) ([]protocol.ConnectedHost, error) {
	list, err := h.ListHosts()
	if CallerIsLimited(ctx) {
		return list, err
	}
	return append(list, protocol.ConnectedHost{ID: "kaji-2", ServerID: "kaji-2", Name: "cloud", Status: "online"}), err
}
func (h listedHosts) Call(_ context.Context, serverID, msg string, _, out any) error {
	list, ok := h.sessions[serverID]
	if !ok {
		return errors.New("timed out")
	}
	var res any = list
	if msg == protocol.MsgFetchWorkspacesReq {
		res = []protocol.Workspace{{ID: "ws-far", Title: "Far", Cwd: "/far", Env: map[string]string{"TOKEN": "hidden-value"}}}
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
func (h listedHosts) ImportProject(context.Context, string, string) (string, error) {
	return "", errors.New("not here")
}

func listText(t *testing.T, cs *sdkmcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || res.IsError {
		t.Fatalf("%s: %+v, %v", name, res, err)
	}
	return res.Content[0].(*sdkmcp.TextContent).Text
}

// TestOneCallListsWhatRunsEverywhere asks for the work on all hosts, of which one has hundreds of finished sessions with long records.
func TestOneCallListsWhatRunsEverywhere(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	here, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Here"}})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC)
	many := []protocol.SessionSnapshot{}
	for i := range 300 {
		many = append(many, protocol.SessionSnapshot{ID: fmt.Sprintf("se-%03d", i), Title: "Finished", Provider: "claude", Status: protocol.SessionStatusIdle, Cwd: "/src", LastError: strings.Repeat("x", 2000), UpdatedAt: at.Add(time.Duration(i) * time.Minute)})
	}
	many[7].Status = protocol.SessionStatusRunning
	many[8].Status = protocol.SessionStatusRunning
	many[8].PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p1", ToolName: "Write", Input: map[string]any{"content": "hidden-value"}}}
	srv.SetRemoteHosts(listedHosts{map[string][]protocol.SessionSnapshot{"kaji-1": many, "kaji-2": {{ID: "se-cloud", Title: "In the cloud", Provider: "codex", Status: protocol.SessionStatusRunning, UpdatedAt: at}}}})
	cs := connect(t, srv, "")

	text := listText(t, cs, "list_sessions", map[string]any{"server_id": "all", "status": "running"})
	var got sessionList
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range got.Sessions {
		ids = append(ids, r.Host+"/"+r.SessionID+"/"+r.WaitsFor)
	}
	if want := []string{"one/se-008/approval", "one/se-007/", "cloud/se-cloud/"}; !slices.Equal(ids, want) || got.More != 0 {
		t.Errorf("what runs = %q and %d more, want %q", ids, got.More, want)
	}
	if len(got.Unreachable) != 2 || got.Unreachable[0] != (unreachableHost{"three", "kaji-3", "timed out"}) || got.Unreachable[1] != (unreachableHost{"four", "kaji-4", "offline"}) {
		t.Errorf("unreachable = %+v", got.Unreachable)
	}
	if strings.Contains(text, "hidden-value") || len(text) > 1200 {
		t.Errorf("the answer has %d characters: %s", len(text), text)
	}

	text = listText(t, cs, "list_sessions", map[string]any{"server_id": "all"})
	got = sessionList{}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Sessions) != listRows || got.More != 302-listRows || len(text) > 8000 {
		t.Errorf("%d sessions and %d more in %d characters", len(got.Sessions), got.More, len(text))
	}
	got = sessionList{}
	call(t, cs, "list_sessions", map[string]any{"server_id": "all", "limit": 1000}, &got)
	if len(got.Sessions) != listRowsMost || !slices.ContainsFunc(got.Sessions, func(r sessionRow) bool { return r.SessionID == here.ID && r.Host == "this host" }) {
		t.Errorf("%d sessions, or this host is missing", len(got.Sessions))
	}
	got = sessionList{}
	call(t, cs, "list_sessions", map[string]any{"server_id": "kaji-1", "status": "waiting"}, &got)
	if len(got.Sessions) != 1 || got.Sessions[0].SessionID != "se-008" || got.Sessions[0].Host != "" {
		t.Errorf("what waits on one host = %+v", got)
	}
	if msg := callErr(t, cs, "list_sessions", map[string]any{"status": "busy"}); !strings.Contains(msg, "use running, waiting, idle or error") {
		t.Errorf("an unknown status: %s", msg)
	}

	if text := listText(t, cs, "list_workspaces", map[string]any{"server_id": "kaji-1"}); !strings.Contains(text, "ws-far") || strings.Contains(text, "hidden-value") {
		t.Errorf("workspaces = %s", text)
	}
	hosts := listText(t, cs, "list_hosts", nil)
	for _, want := range []string{"kaji-2", "did not answer: timed out", "offline"} {
		if !strings.Contains(hosts, want) {
			t.Errorf("the hosts lack %q: %s", want, hosts)
		}
	}
	// A conversation can move to every host of that list.
	if h, err := resolveMoveHost(t.Context(), srv.remote.get(), "cloud"); err != nil || h.ServerID != "kaji-2" {
		t.Errorf("a move to a host that only the control computer reaches: %+v, %v", h, err)
	}

	// A client with limited rights gets no more hosts than before.
	limited := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientRead))
	for tool, args := range map[string]map[string]any{"list_hosts": nil, "list_sessions": {"server_id": "all"}} {
		if text := listText(t, limited, tool, args); !strings.Contains(text, "kaji-1") || strings.Contains(text, "kaji-2") {
			t.Errorf("%s with limited rights: %s", tool, text)
		}
	}
}

// TestOnlyListsRunWithoutAQuestion holds the tools that a bot may use without a question to a list that somebody wrote: a tool that is added later asks.
func TestOnlyListsRunWithoutAQuestion(t *testing.T) {
	want := []string{"list_hosts", "list_labels", "list_sessions", "list_workspaces"}
	for tool, need := range toolPermissions {
		if got := session.ListsWithoutQuestion(tool); got != slices.Contains(want, tool) || got && need != protocol.PermWorkspaceRead {
			t.Errorf("%s runs without a question: %v", tool, got)
		}
	}
	for _, tool := range append([]string{"list_everything", "list_sessions_and_more", ""}, "List_sessions") {
		if session.ListsWithoutQuestion(tool) {
			t.Errorf("%q, which nobody listed, runs without a question", tool)
		}
	}
	for _, tool := range want {
		if _, ok := toolPermissions[tool]; !ok {
			t.Errorf("%s is no tool", tool)
		}
	}
}
