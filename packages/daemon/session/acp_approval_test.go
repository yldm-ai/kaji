//go:build !js

package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const fakeACPAgentEnv = "KAJI_TEST_FAKE_ACP_AGENT"

// TestFakeACPAgent is no test of its own: started by acpApprovalSession it is an agent that asks before each line of the prompt, which it runs as a command, in the words of Antigravity.
func TestFakeACPAgent(t *testing.T) {
	if os.Getenv(fakeACPAgentEnv) == "" {
		t.Skip("started by other tests")
	}
	out := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	var promptID json.RawMessage
	var commands []string
	ran := 0
	next := func() {
		if ran == len(commands) {
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": fmt.Sprintf("ran %d", ran)}}}})
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]any{"stopReason": "end_turn"}})
			return
		}
		_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": "perm", "method": "session/request_permission", "params": map[string]any{
			"toolCall": map[string]any{"toolCallId": fmt.Sprintf("call-%d", ran), "name": "run_command", "kind": "execute", "title": commands[ran], "rawInput": map[string]any{"CommandLine": commands[ran]}},
			"options":  []map[string]any{{"optionId": "allow", "kind": "allow_once"}, {"optionId": "deny", "kind": "reject_once"}},
		}})
	}
	for in.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			} `json:"params"`
			Result struct {
				Outcome struct {
					OptionID string `json:"optionId"`
				} `json:"outcome"`
			} `json:"result"`
		}
		if json.Unmarshal(in.Bytes(), &msg) != nil {
			continue
		}
		switch {
		case msg.Method == "" && msg.Result.Outcome.OptionID == "allow":
			ran++
			next()
		case msg.Method == "":
			commands = commands[:ran]
			next()
		case msg.Method == "session/prompt":
			promptID, commands, ran = msg.ID, nil, 0
			for _, p := range msg.Params.Prompt {
				for line := range strings.Lines(p.Text) {
					if cmd, ok := strings.CutPrefix(strings.TrimSpace(line), "run: "); ok {
						commands = append(commands, cmd)
					}
				}
			}
			next()
		case msg.Method == "session/new":
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "acp-1"}})
		case len(msg.ID) > 0:
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true}}})
		}
	}
	os.Exit(0)
}

func acpApprovalSession(t *testing.T) (*Manager, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the agent is started by a shell script")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agent.sh")
	if err := os.WriteFile(bin, []byte(fmt.Sprintf("#!/bin/sh\n%s=1 exec %q -test.run='^TestFakeACPAgent$'\n", fakeACPAgentEnv, exe)), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(providers.NewACPProvider(providers.ACPProviderSpec{ID: "fake-acp", Label: "Fake", Vendor: "antigravity", Command: bin, Args: []string{"acp"}}, protocol.ProviderUserConf{BinaryPath: bin}))
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "fake-acp", Mode: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	return mgr, snap.ID
}

// await returns the session once ok holds.
func awaitSession(t *testing.T, mgr *Manager, id, what string, ok func(protocol.SessionSnapshot) bool) protocol.SessionSnapshot {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		snap, _ := mgr.Get(id)
		if ok(snap) {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: state %s, status %s, error %q, pending %+v, queue %+v, rules %+v", what, protocol.SessionHookState(snap), snap.Status, snap.LastError, snap.PendingPermissions, snap.QueuedMessages, snap.PermissionRules)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func needsInput(s protocol.SessionSnapshot) bool { return len(s.PendingPermissions) > 0 }

// One "always" lets the turn go on to its end, and the message sent meanwhile runs after it.
func TestAlwaysAllowResumesAnACPSession(t *testing.T) {
	t.Parallel()
	mgr, id := acpApprovalSession(t)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "run: touch one\nrun: mkdir two\nrun: rm -r two"}); err != nil {
		t.Fatal(err)
	}
	snap := awaitSession(t, mgr, id, "the first command did not ask", needsInput)
	if p := snap.PendingPermissions[0]; p.ToolName != "Shell" || p.Command != "touch one" {
		t.Errorf("asked for %q, command %q", p.ToolName, p.Command)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "run: touch three"}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: id, PermissionID: snap.PendingPermissions[0].ID, Decision: protocol.PermissionAllowAlways, Scope: protocol.PermissionScopeTool}); err != nil {
		t.Fatal(err)
	}
	snap = awaitSession(t, mgr, id, "the session did not go on after the approval", func(s protocol.SessionSnapshot) bool {
		return s.Status == protocol.SessionStatusIdle && len(s.QueuedMessages) == 0 && s.LastAssistantText == "ran 1"
	})
	if protocol.SessionNeedsInput(snap) || len(snap.PermissionRules) != 1 || snap.PermissionRules[0].Tool != "Shell" {
		t.Errorf("after the turns: needs input %v, rules %+v", protocol.SessionNeedsInput(snap), snap.PermissionRules)
	}
}

// A narrower answer still asks about everything else.
func TestNarrowApprovalsOfAnACPSessionAskAgain(t *testing.T) {
	t.Parallel()
	mgr, id := acpApprovalSession(t)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "run: go test ./a\nrun: go test ./b\nrun: rm -r two\nrun: rm -r three"}); err != nil {
		t.Fatal(err)
	}
	var asked []string
	for i, answer := range []protocol.PermissionResponseRequest{alwaysCommand, {Decision: protocol.PermissionAllowOnce}, {Decision: protocol.PermissionDeny}} {
		snap := awaitSession(t, mgr, id, fmt.Sprintf("request %d", i), needsInput)
		p := snap.PendingPermissions[0]
		asked = append(asked, p.Command)
		answer.SessionID, answer.PermissionID = id, p.ID
		if err := mgr.ResolvePermission(answer); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"go test ./a", "rm -r two", "rm -r three"}; !slices.Equal(asked, want) {
		t.Errorf("asked for %q, want %q", asked, want)
	}
	awaitSession(t, mgr, id, "the turn did not end", func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle })
}
