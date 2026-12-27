//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// toolProvider asks for the request that its prompt names.
type toolProvider struct {
	*providers.MockProvider
	asks map[string]protocol.SessionPermissionRequest
}

func (p *toolProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	resp, err := req.AskPermissionDetailed(ctx, p.asks[req.Prompt])
	sink.OnAssistantDelta(string(resp.Decision))
	return providers.TurnResult{}, err
}

// Whoever gets the event can decide without a look at the session, and what is harmless does not reach them.
func TestPermissionRequestsArePushedWhole(t *testing.T) {
	p := &toolProvider{MockProvider: providers.NewMockProvider(), asks: map[string]protocol.SessionPermissionRequest{
		"push":  {ToolName: "Bash", Title: "Bash", Command: "git push origin main --force", Description: "Push the branch", Input: map[string]any{"command": "git push origin main --force", "description": "Push the branch", "timeout": 1000}},
		"write": {ToolName: "Write", FilePath: "/tmp/a", Input: map[string]any{"file_path": "/tmp/a", "content": strings.Repeat("x", 3*maxAskedText)}},
		"tool":  {ToolName: "mcp__mail__send", Title: "mcp__mail__send", Description: "mcp__mail__send", Input: map[string]any{"to": "someone", "api_key": "k", "text": "password: hunter2"}},
		"look":  {ToolName: "Bash", Command: "git status && git fetch origin", Input: map[string]any{}},
		"list":  {ToolName: "mcp__kaji__list_sessions"},
		"spawn": {ToolName: "mcp__kaji__create_session", Input: map[string]any{"prompt": "x"}},
	}}
	host, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	center, cl, events := startControlCenter(t, "[session.idle, session.permission_requested]")
	addControlHost(t, center, cl, "alpha", host)
	center.control.mu.Lock()
	var hostID string
	for id := range center.control.hosts {
		hostID = id
	}
	center.control.mu.Unlock()

	ask := func(prompt string, by protocol.WorkspaceProvenance) protocol.HookEvent {
		t.Helper()
		start := time.Now()
		id := dispatch(t, host, prompt, by)
		ev := nextControlEvent(t, events, prompt, about(id))
		if ev.Type != protocol.HookSessionPermission {
			return ev
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s: the event took %s", prompt, took)
		}
		n := ev.Needs[0]
		if want := "kaji permit allow " + id + " " + n.RequestID + " --on " + hostID; n.Commands == nil || n.Commands.Approve != want || n.Commands.Deny == "" {
			t.Errorf("%s: commands %+v, want %s", prompt, n.Commands, want)
		}
		if err := host.sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: id, PermissionID: n.RequestID, Decision: protocol.PermissionAllowOnce}); err != nil {
			t.Fatal(err)
		}
		if end := nextControlEvent(t, events, "the end", about(id)); end.Type != protocol.HookSessionIdle {
			t.Errorf("%s: after the answer came %s", prompt, end.Type)
		}
		return ev
	}

	ev := ask("push", protocol.ProvenanceCLI)
	if ev.Type != protocol.HookSessionPermission || ev.HostName != "alpha" {
		t.Fatalf("event %+v", ev)
	}
	if n := ev.Needs[0]; !n.Destructive || n.Request.Reason == "" || !strings.Contains(ev.Summary, "destructive") {
		t.Errorf("push should be marked destructive: need=%+v summary=%q", n, ev.Summary)
	}
	if r := ev.Needs[0].Request; r.Tool != "Bash" || r.Command != "git push origin main --force" || r.Directory == "" || r.Description != "Push the branch" || len(r.Input) != 1 || r.Shortened {
		t.Errorf("push: %+v", r)
	}
	if ev = ask("write", protocol.ProvenanceCLI); ev.Needs[0].Destructive || ev.Needs[0].Request.File != "/tmp/a" || !ev.Needs[0].Request.Shortened {
		t.Error("a long file is not marked as shortened or wrongly marked destructive")
	}
	if ev = ask("tool", protocol.ProvenanceCLI); ev.Needs[0].Request.Input["to"] != "someone" || strings.Contains(ev.Needs[0].Request.Input["text"].(string), "hunter2") || !strings.Contains(ev.Summary, "someone") {
		t.Errorf("tool: %+v, %s", ev.Needs[0].Request, ev.Summary)
	}
	ask("spawn", protocol.ProvenanceCLI)
	for _, prompt := range []string{"look", "list"} {
		if ev = ask(prompt, protocol.ProvenanceCLI); ev.Type != protocol.HookSessionIdle {
			t.Errorf("%s waited: %s", prompt, ev.Summary)
		}
		// A person in front of the session decides for themselves.
		if ev = ask(prompt, protocol.ProvenanceUser); ev.Type != protocol.HookSessionPermission {
			t.Errorf("%s of a person was approved for them", prompt)
		}
	}
	if _, err := host.cfgMgr.SetConfigValue("auto_approve", "off"); err != nil {
		t.Fatal(err)
	}
	if ev = ask("look", protocol.ProvenanceCLI); ev.Type != protocol.HookSessionPermission {
		t.Error("auto_approve: off approves")
	}
	if _, err := host.cfgMgr.SetConfigValue("auto_approve", "maybe"); err == nil {
		t.Error("auto_approve takes any value")
	}
}

// A form comes with its options and how to answer it.
func TestQuestionsArePushedWhole(t *testing.T) {
	_, host, _, events := startAskingHost(t, false)
	id := dispatch(t, host, "form:Which database should I use?", protocol.ProvenanceCLI)
	n := nextControlEvent(t, events, "the question", about(id)).Needs[0]
	if r := n.Request; r == nil || len(r.Questions) != 1 || len(r.Questions[0].Options) != 2 || r.Questions[0].Question != "Which database should I use?" {
		t.Fatalf("request %+v", r)
	}
	if !strings.HasPrefix(n.Commands.Answer, "kaji question answer "+id+" --on ") || !strings.HasSuffix(n.Commands.Answer, " --question "+n.RequestID+" ANSWER") {
		t.Errorf("commands %+v", n.Commands)
	}
}

// Destructive permission requests are never auto-approved, arrive under 5s marked destructive with commands, and escalate via session.stuck even when permission/question events are omitted from control_center.events.
func TestDestructivePermissionsEscalateUnder5s(t *testing.T) {
	home, _ := os.UserHomeDir()
	p := &toolProvider{MockProvider: providers.NewMockProvider(), asks: map[string]protocol.SessionPermissionRequest{
		"rm":     {ToolName: "Bash", Command: "rm -rf /tmp/kaji-target", Description: "Delete folder"},
		"reset":  {ToolName: "Bash", Command: "git reset --hard HEAD~1"},
		"sudo":   {ToolName: "Bash", Command: "sudo cat /etc/hosts"},
		"sshkey": {ToolName: "Read", FilePath: filepath.Join(home, ".ssh", "id_rsa")},
		"etc":    {ToolName: "Write", FilePath: "/etc/hosts"},
		"force":  {ToolName: "Bash", Command: "git push origin main --force"},
		"safe":   {ToolName: "Bash", Command: "git status -sb"},
	}}
	host, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)

	center, cl, events := startControlCenter(t, "[session.idle, session.permission_requested]")
	addControlHost(t, center, cl, "alpha", host)

	// Low-risk request auto-approves under 5s without emitting a permission push.
	start := time.Now()
	safeID := dispatch(t, host, "safe", protocol.ProvenanceCLI)
	if ev := nextControlEvent(t, events, "safe", about(safeID)); ev.Type != protocol.HookSessionIdle {
		t.Fatalf("low-risk request did not auto-approve: %+v", ev)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("low-risk auto-approve took %s, want < 5s", took)
	}

	// Every destructive request is pushed immediately (< 5s), flagged destructive, and stays blocked until denied.
	for _, prompt := range []string{"rm", "reset", "sudo", "sshkey", "etc"} {
		begin := time.Now()
		id := dispatch(t, host, prompt, protocol.ProvenanceCLI)
		ev := nextControlEvent(t, events, prompt, about(id))
		if took := time.Since(begin); took > 5*time.Second {
			t.Errorf("%s: escalation took %s, want < 5s", prompt, took)
		}
		if ev.Type != protocol.HookSessionPermission || len(ev.Needs) != 1 {
			t.Fatalf("%s: event %+v", prompt, ev)
		}
		n := ev.Needs[0]
		if !n.Destructive || n.Request == nil || n.Request.Reason == "" || n.Commands == nil || n.Commands.Approve == "" || n.Commands.Deny == "" {
			t.Fatalf("%s: need %+v, want destructive with reason and commands", prompt, n)
		}
		if !strings.Contains(ev.Summary, "destructive") {
			t.Errorf("%s: summary %q does not mention destructive", prompt, ev.Summary)
		}
		if err := host.sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: id, PermissionID: n.RequestID, Decision: protocol.PermissionDeny}); err != nil {
			t.Fatal(err)
		}
		if end := nextControlEvent(t, events, prompt+" done", about(id)); end.Type != protocol.HookSessionIdle {
			t.Errorf("%s: after deny came %s", prompt, end.Type)
		}
	}

	// Even when a control center subscribes only to session.idle, destructive requests still escalate immediately via session.stuck.
	minCenter, minCl, minEvents := startControlCenter(t, "[session.idle]")
	addControlHost(t, minCenter, minCl, "alpha", host)
	begin := time.Now()
	id := dispatch(t, host, "force", protocol.ProvenanceCLI)
	ev := nextControlEvent(t, minEvents, "minimal escalation", about(id))
	if took := time.Since(begin); took > 5*time.Second {
		t.Fatalf("minimal escalation took %s, want < 5s", took)
	}
	if ev.Type != protocol.HookSessionStuck || ev.Stuck == nil || ev.Stuck.Reason != protocol.StuckDestructiveApproval || len(ev.Needs) != 1 || !ev.Needs[0].Destructive || ev.Needs[0].Commands == nil || ev.Needs[0].Commands.Deny == "" {
		t.Fatalf("minimal escalation event = %+v", ev)
	}
	if err := host.sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: id, PermissionID: ev.Needs[0].RequestID, Decision: protocol.PermissionDeny}); err != nil {
		t.Fatal(err)
	}
}
