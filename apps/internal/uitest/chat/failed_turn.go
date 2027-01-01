//go:build !js

package chat

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// signedOutClaude answers every message as Claude Code does without a sign-in.
const signedOutClaude = `#!/usr/bin/env python3
import json, sys
a = sys.argv[1:]
if a[:1] == ["--version"]: print("2.1.358 (Claude Code)"); sys.exit(0)
if a[:1] == ["auth"]: print("Not logged in"); sys.exit(1)
def emit(v): print(json.dumps(v), flush=True)
for line in sys.stdin:
    try: m = json.loads(line)
    except Exception: continue
    if m.get("type") == "control_request":
        emit({"type": "control_response", "response": {"subtype": "success", "request_id": m["request_id"]}})
    if m.get("type") == "user":
        poor = "invoice" in json.dumps(m)
        text = "Credit balance is too low" if poor else "Invalid API key · Please run /login"
        emit({"type": "system", "subtype": "init", "session_id": "s1"})
        emit({"type": "assistant", "error": "billing_error" if poor else "authentication_failed", "session_id": "s1", "message": {"id": "synthetic", "content": [{"type": "text", "text": text}]}})
        emit({"type": "result", "subtype": "success", "is_error": True, "result": text, "session_id": "s1"})
`

// FailedTurn covers the first errors of a new user: one whose model could not be reached is tried again with a press and is in the conversation once, one without a sign-in names the agent and leads to where it signs in, and one without credit says whose account is empty.
func FailedTurn(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(signedOutClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	path := bin + ":" + os.Getenv("PATH")
	t.Setenv("PATH", path)
	d := fixture.StartTestDaemon(t)
	t.Setenv("PATH", path)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.TurnRetries = 0
	// The machine may have Codex, which would go on with the turn of an empty account instead of showing its error.
	cfg.ProviderFallback = false
	cfg.AccountPool = false
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "failed-turn-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	open := func(title string, session protocol.SessionConfig, prompt string) string {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title, InitialSession: &session, InitialPrompt: prompt})
		if err != nil || res.Session == nil {
			t.Fatalf("create workspace: %v", err)
		}
		fixture.RevealRow(app, res.Workspace.ID)
		app.Press("id:ws-row-" + res.Workspace.ID)
		return res.Session.ID
	}

	// 1. The model cannot be reached: the same message goes out again.
	id := open("Nightly build", protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Test fixer"}, "Fix the failing test during an outage")
	app.WaitFor("text:"+locales.In("en").TurnServiceAway(), 15*time.Second)
	app.WaitFor("id:session-conversation >> text:API Error: 529 Overloaded", 3*time.Second)
	if app.Exists("id:chat-repair") {
		t.Error("the error leads to settings that cannot help")
	}
	app.Settle()
	app.Screenshot("failed-turn/service-away")
	prompts := func() (n int, last protocol.TimelineRow) {
		res, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: id})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res.Rows {
			if !r.Retired && r.Item.Type == protocol.TimelineUserMessage {
				n++
			}
			if !r.Retired {
				last = r
			}
		}
		return n, last
	}
	_, first := prompts()
	app.Press("id:chat-try-again")
	// The new turn fails as well: the demo agent's outage lasts as long as the message speaks of it.
	app.WaitUntil(20*time.Second, func() bool {
		_, last := prompts()
		return last.Sequence > first.Sequence && last.Item.Type == protocol.TimelineError
	})
	if n, _ := prompts(); n != 1 {
		t.Fatalf("the conversation has the message %d times", n)
	}

	// 2. Nobody is signed in: the error names the agent, and its button opens the place to sign in.
	open("Release notes", protocol.SessionConfig{Provider: "claude", Title: "Writer"}, "Write the release notes")
	app.WaitFor("id:chat-sign-in", 20*time.Second)
	app.WaitFor("text:"+locales.In("en").TurnSignIn("Claude Code"), 3*time.Second)
	app.WaitFor("id:workspace-surface >> text:Invalid API key · Please run /login", 3*time.Second)
	app.Settle()
	app.Screenshot("failed-turn/sign-in")
	app.Press("id:chat-sign-in")
	app.WaitFor("id:provider-detail-dialog >> id:onboarding-agent-login", 10*time.Second)
	app.Settle()
	app.Screenshot("failed-turn/agent-details")
	app.Key("escape")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:chat-sign-in", 5*time.Second)

	// 3. The account is empty: the error says whose it is and leads to that agent.
	open("Billing", protocol.SessionConfig{Provider: "claude", Title: "Bookkeeper"}, "Check the invoice")
	app.WaitFor("text:"+locales.In("en").TurnNoCredit("Claude Code"), 20*time.Second)
	app.WaitFor("id:session-conversation >> text:Credit balance is too low", 3*time.Second)
	app.Press("id:chat-agent-account")
	app.WaitFor("id:provider-detail-dialog", 10*time.Second)
}
