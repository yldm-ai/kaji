//go:build !js

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func runCLICapture(t *testing.T, daemonAddr string, args ...string) string {
	t.Helper()
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = oldStdout }()

	cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.FlagToken, cmdutil.FlagFormat, cmdutil.FlagJSONOut, cmdutil.FlagQuiet, cmdutil.FlagNoHeaders = "", "", "", cmdutil.FormatTable, false, false, false
	root := newRootCmd()
	fullArgs := append([]string{"--host", daemonAddr, "-o", "json"}, args...)
	root.SetArgs(fullArgs)
	var errBuf bytes.Buffer
	root.SetErr(&errBuf)
	execErr := root.Execute()
	_ = w.Close()
	out, _ := io.ReadAll(r)
	_ = r.Close()
	if execErr != nil {
		t.Fatalf("kaji %v failed: %v\nstderr: %s\nstdout: %s", args, execErr, errBuf.String(), string(out))
	}
	return string(out)
}

func TestBotCLIEndToEnd(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// templates
	tplJSON := runCLICapture(t, d.Addr(), "bot", "templates")
	var tpls []protocol.BotTemplate
	if err := json.Unmarshal([]byte(tplJSON), &tpls); err != nil {
		t.Fatalf("decode templates: %v\n%s", err, tplJSON)
	}
	if len(tpls) != 24 {
		t.Fatalf("expected 24 templates, got %d", len(tpls))
	}

	// create from template + list + pause/resume
	createJSON := runCLICapture(t, d.Addr(), "bot", "create", "--template", "pr-review", "--provider", "demo")
	var created protocol.Bot
	if err := json.Unmarshal([]byte(createJSON), &created); err != nil {
		t.Fatalf("decode created bot: %v", err)
	}
	if created.Handle != "pr-review" {
		t.Fatalf("expected handle pr-review, got %q", created.Handle)
	}
	lsJSON := runCLICapture(t, d.Addr(), "bot", "ls")
	if !strings.Contains(lsJSON, "pr-review") {
		t.Fatalf("bot ls missing pr-review: %s", lsJSON)
	}
	_ = runCLICapture(t, d.Addr(), "bot", "pause", "pr-review")
	_ = runCLICapture(t, d.Addr(), "bot", "resume", "pr-review")

	// soul & memory upkeep/undo
	_ = runCLICapture(t, d.Addr(), "bot", "soul", "set", "pr-review", "# Soul\nCheck edge cases.")
	_ = runCLICapture(t, d.Addr(), "bot", "memory", "set", "pr-review", "# Memory\n- Dup line\n- Dup line")
	_ = runCLICapture(t, d.Addr(), "bot", "memory", "upkeep", "pr-review")
	_ = runCLICapture(t, d.Addr(), "bot", "memory", "undo", "pr-review")

	// items + reply
	itemJSON := runCLICapture(t, d.Addr(), "bot", "item", "create", "pr-review", "Ship", "fix", "--status", "needs_you")
	var item protocol.BotItem
	if err := json.Unmarshal([]byte(itemJSON), &item); err != nil {
		t.Fatalf("decode item: %v", err)
	}
	_ = runCLICapture(t, d.Addr(), "bot", "item", "reply", item.ID, "Go ahead")
	_ = runCLICapture(t, d.Addr(), "bot", "item", "close", item.ID)

	// access + connectors
	_ = runCLICapture(t, d.Addr(), "bot", "access", "add", "pr-review", "U100", "--source", "slack", "--name", "Bob")
	_ = runCLICapture(t, d.Addr(), "bot", "access", "owner-only", "pr-review")
	connJSON := runCLICapture(t, d.Addr(), "bot", "connector", "add", "pr-review", "webhook")
	var conn protocol.BotConnector
	if err := json.Unmarshal([]byte(connJSON), &conn); err != nil {
		t.Fatalf("decode connector: %v", err)
	}
	rotJSON := runCLICapture(t, d.Addr(), "bot", "connector", "rotate-key", conn.ID)
	if !strings.Contains(rotJSON, "webhookSecret") {
		t.Fatalf("expected webhookSecret in rotate-key output: %s", rotJSON)
	}

	// import scan & apply
	srcDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(srcDir, "SOUL.md"), []byte("# Helper\nHelp team.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, ".env"), []byte("TOKEN=secret\n"), 0o600)
	scanJSON := runCLICapture(t, d.Addr(), "bot", "import", "scan", srcDir)
	if !strings.Contains(scanJSON, `"skippedSecrets": 1`) {
		t.Fatalf("expected skippedSecrets=1 in scan output: %s", scanJSON)
	}
	applyJSON := runCLICapture(t, d.Addr(), "bot", "import", "apply", srcDir, "--name", "Imported CLI", "--provider", "demo")
	if !strings.Contains(applyJSON, "imported-cli") {
		t.Fatalf("expected imported-cli in apply output: %s", applyJSON)
	}

	// inspect, soul show, memory show/topic/skill, look-around, suggestions, group, worker, delete
	if out := runCLICapture(t, d.Addr(), "bot", "inspect", "pr-review"); !strings.Contains(out, "pr-review") {
		t.Fatalf("inspect missing pr-review: %s", out)
	}
	_ = runCLICapture(t, d.Addr(), "bot", "soul", "show", "pr-review")
	_ = runCLICapture(t, d.Addr(), "bot", "memory", "topic", "pr-review", "release-notes", "Keep notes short.")
	_ = runCLICapture(t, d.Addr(), "bot", "memory", "skill", "pr-review", "hotfix-check", "Verify rollback steps.")
	if out := runCLICapture(t, d.Addr(), "bot", "memory", "show", "pr-review"); !strings.Contains(out, "release-notes") || !strings.Contains(out, "hotfix-check") {
		t.Fatalf("memory show missing topic/skill: %s", out)
	}
	_ = runCLICapture(t, d.Addr(), "bot", "item", "create", "pr-review", "Planned", "audit", "--status", "planned")
	laJSON := runCLICapture(t, d.Addr(), "bot", "look-around", "pr-review")
	var la protocol.BotLookAroundResult
	if err := json.Unmarshal([]byte(laJSON), &la); err != nil || len(la.Suggestions) == 0 {
		t.Fatalf("expected look-around suggestions, err=%v raw=%s", err, laJSON)
	}
	_ = runCLICapture(t, d.Addr(), "bot", "suggestion", "ls", "pr-review")
	_ = runCLICapture(t, d.Addr(), "bot", "suggestion", "dismiss", la.Suggestions[0].ID)

	grpJSON := runCLICapture(t, d.Addr(), "bot", "group", "create", "CLI Desk", "--member", "pr-review", "--member", "imported-cli")
	var grp protocol.BotGroup
	if err := json.Unmarshal([]byte(grpJSON), &grp); err != nil {
		t.Fatalf("decode group: %v", err)
	}
	_ = runCLICapture(t, d.Addr(), "bot", "group", "ls")
	_ = runCLICapture(t, d.Addr(), "bot", "group", "send", grp.ID, "Ping @pr-review check CI")
	if out := runCLICapture(t, d.Addr(), "bot", "group", "messages", grp.ID); !strings.Contains(out, "Ping @pr-review") {
		t.Fatalf("group messages missing sent message: %s", out)
	}
	_ = runCLICapture(t, d.Addr(), "bot", "group", "delete", grp.ID)

	_ = runCLICapture(t, d.Addr(), "bot", "chat", "pr-review", "Summarize open work")
	_ = runCLICapture(t, d.Addr(), "bot", "worker", "pr-review", "--prompt", "Check flaky tests")
	_ = runCLICapture(t, d.Addr(), "bot", "connector", "toggle", "pr-review", conn.ID, "--enable=false")
	_ = runCLICapture(t, d.Addr(), "bot", "connector", "remove", conn.ID)
	_ = runCLICapture(t, d.Addr(), "bot", "delete", "imported-cli")
}

func TestBotPluginConnector(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	install := func(id, more string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte("id: "+id+"\nname: "+id+"\nserver:\n  command: [\"cat\"]\n"+more), 0o644); err != nil {
			t.Fatal(err)
		}
		return runCLICapture(t, d.Addr(), "plugin", "install", dir)
	}
	if out := install("qq-bridge", "chat:\n  service: QQ\n"); !strings.Contains(out, `"service": "QQ"`) {
		t.Fatalf("installing does not say that the plugin brings chats: %s", out)
	}
	install("plain", "")
	runCLICapture(t, d.Addr(), "bot", "create", "Helper", "--provider", "demo")
	for _, wrong := range [][]string{{}, {"--plugin", "plain"}, {"--plugin", "missing"}} {
		if runCLIError(d.Addr(), append([]string{"bot", "connector", "add", "helper", "plugin"}, wrong...)...) == nil {
			t.Errorf("a plugin connector was added with %v", wrong)
		}
	}
	runCLICapture(t, d.Addr(), "bot", "connector", "add", "helper", "plugin", "--plugin", "qq-bridge")
	list := func() protocol.BotConnector {
		t.Helper()
		var conns []protocol.BotConnector
		if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "bot", "connector", "list", "helper")), &conns); err != nil || len(conns) != 1 {
			t.Fatalf("connectors = %+v, %v", conns, err)
		}
		return conns[0]
	}
	// Plugins are off until the user turns them on as a whole.
	if c := list(); c.AppID != "qq-bridge" || !c.Enabled || c.Problem != protocol.BotConnectorProblemPluginOff {
		t.Errorf("connector = %+v", c)
	}
	if runCLIError(d.Addr(), "bot", "access", "add", "helper", "qq-bridge:*", "--source", "plugin") == nil {
		t.Error("every chat of a plugin was allowed at once")
	}
	runCLICapture(t, d.Addr(), "bot", "access", "add", "helper", "qq-bridge:room:7", "--source", "plugin")
	var chats []protocol.BotChat
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "bot", "chats", "helper")), &chats); err != nil || len(chats) != 1 || chats[0].Name != "room:7" || chats[0].Problem == "" {
		t.Fatalf("chats = %+v, %v", chats, err)
	}
	if runCLIError(d.Addr(), "bot", "write", chats[0].Address, "hello") == nil {
		t.Error("a message went to a plugin that is off")
	}
	schedule := func(args ...string) protocol.Schedule {
		t.Helper()
		var sc protocol.Schedule
		if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), append([]string{"schedule"}, args...)...)), &sc); err != nil {
			t.Fatal(err)
		}
		return sc
	}
	sc := schedule("create", "Report", "--cron", "0 0 1 1 *", "--bot", "helper", "--deliver-to", chats[0].Address)
	if sc.DeliverTo != chats[0].Address {
		t.Errorf("schedule = %+v", sc)
	}
	if sc = schedule("update", sc.ID, "--deliver-to", "none"); sc.DeliverTo != "" {
		t.Errorf("schedule = %+v", sc)
	}
	if runCLIError(d.Addr(), "schedule", "update", sc.ID, "--deliver-to", "conn-none:1") == nil {
		t.Error("a schedule took a chat that is not there")
	}
	runCLICapture(t, d.Addr(), "plugin", "remove", "qq-bridge")
	if c := list(); c.Enabled || c.Problem != protocol.BotConnectorProblemPluginGone {
		t.Errorf("after the plugin was removed: %+v", c)
	}
}
