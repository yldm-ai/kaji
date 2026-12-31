//go:build !js && !windows

package server

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// toolPlugin answers as a plugin that gives every session one tool.
const toolPlugin = `#!/bin/sh
while read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"requestId":"\([^"]*\)".*/\1/p')
  case "$line" in
  *'"type":"initialize"'*) echo '{"type":"ready","hooks":["session.open.before"],"tools":[{"name":"add","description":"Add","inputSchema":{"type":"object"}}]}' ;;
  *'"type":"hook"'*) echo '{"type":"result","requestId":"'"$id"'","output":{"env":{},"tools":["add"]}}' ;;
  *'"type":"shutdown"'*) exit 0 ;;
  esac
done
`

// TestPluginToolsEndWithTheirSession attaches the tools of a plugin to sessions and expects their address to work until the session is deleted, archived, or done with the turn that it was archived in.
func TestPluginToolsEndWithTheirSession(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"serve.sh": toolPlugin, "kaji-plugin.yaml": "id: adder\nname: Adder\nversion: 1.0.0\nserver:\n  command: [\"./serve.sh\"]\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if _, err := cl.InstallPluginSource(ctx, protocol.PluginSourceInstallRequest{Source: dir}); err != nil {
		t.Fatal(err)
	}
	if err := cl.SetPluginsEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.TogglePlugin(ctx, "adder", true); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the plugin to run", func() bool {
		p, ok := d.plugins.Get("adder")
		return ok && p.Status == protocol.PluginStatusRunning
	})
	hooks := sessionPluginHooks{d: d}
	attach := func() (protocol.SessionSnapshot, string) {
		t.Helper()
		snap, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		launch, err := hooks.BeforeOpen(ctx, snap, "create", nil)
		if err != nil {
			t.Fatal(err)
		}
		return snap, launch.McpServers["plugin-adder"].URL
	}
	works := func(url string) bool {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode == http.StatusOK
	}

	_, other := attach()
	deleted, url := attach()
	if !works(url) {
		t.Fatal("the tools of a session do not answer")
	}
	if err := cl.DeleteSession(ctx, deleted.ID); err != nil {
		t.Fatal(err)
	}
	if works(url) {
		t.Error("the tools of a deleted session still answer")
	}
	archived, url := attach()
	if _, err := d.sessions.Archive(archived.ID, true); err != nil {
		t.Fatal(err)
	}
	if works(url) {
		t.Error("the tools of an archived session still answer")
	}
	// Archived in the middle of a turn, the agent goes on to its end.
	working, url := attach()
	working.Archived, working.Status = true, protocol.SessionStatusRunning
	hooks.Archived(working)
	if !works(url) {
		t.Error("the tools ended before the turn")
	}
	working.Status = protocol.SessionStatusIdle
	hooks.TurnFinished(working, "turn-1", map[string]any{"kind": "completed"})
	if works(url) {
		t.Error("the tools of a session that was archived while it worked still answer")
	}
	if !works(other) {
		t.Error("the tools of another session ended too")
	}
}
