//go:build !js

package session

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPermissionRequestMasksSecrets(t *testing.T) {
	const value = "tok-9b1e57c3d2"
	sink := &managerSink{red: secrets.NewRedactor(map[string]string{"API_TOKEN": value})}
	input := map[string]any{"command": "curl -H 'Authorization: Bearer " + value + "' https://example.test", "args": []any{value}}
	req := sink.redactPermission(protocol.SessionPermissionRequest{
		ToolName: "curl -H 'Authorization: Bearer " + value + "' https://example.test",
		Title:    "Run curl with " + value,
		Command:  "curl -H 'Authorization: Bearer " + value + "' https://example.test",
		Input:    input,
	})
	b, _ := json.Marshal(req)
	if strings.Contains(string(b), value) {
		t.Fatalf("permission request carries the value: %s", b)
	}
	if !strings.Contains(req.Command, protocol.RedactedMarker("API_TOKEN")) {
		t.Fatalf("command = %q, want the marker", req.Command)
	}
	if !strings.Contains(input["command"].(string), value) {
		t.Fatal("masking changed the provider's own copy of the input")
	}
	if got := (&managerSink{}).redactPermission(protocol.SessionPermissionRequest{Command: value}); got.Command != value {
		t.Fatalf("a sink without secrets changed the request: %q", got.Command)
	}
}

const shownSecret = "tok-9b1e57c3d2"

func newSecretProbe(t *testing.T) *streamProbe {
	p := newStreamProbe(t)
	p.mgr.SetSecretSource(briefSecrets{"API_TOKEN": shownSecret})
	p.sink.red = p.mgr.redactorFor(protocol.SessionSnapshot{})
	return p
}

// hides fails when the secret is in the saved conversation, in the session or in anything sent to the clients.
func (p *streamProbe) hides(want string) {
	p.t.Helper()
	rows, _, _, err := p.mgr.store.FetchTimeline(p.sink.sessionID, 0, 100, false)
	if err != nil {
		p.t.Fatal(err)
	}
	snap, _ := p.mgr.Get(p.sink.sessionID)
	for what, v := range map[string]any{"rows": rows, "session": snap, "events": p.events} {
		b, err := json.Marshal(v)
		if err != nil {
			p.t.Fatal(err)
		}
		if strings.Contains(string(b), shownSecret) {
			p.t.Errorf("the %s carry the secret: %s", what, b)
		}
	}
	if b, _ := json.Marshal([]any{rows, snap}); want != "" && !strings.Contains(string(b), want) {
		p.t.Errorf("nothing says %q: %s", want, b)
	}
}

// Agents that speak ACP name a call by its title, which can be the whole command.
func TestCallNamedByItsCommandMasksSecrets(t *testing.T) {
	command := "deploy --token " + shownSecret
	marker := protocol.RedactedMarker("API_TOKEN")
	for name, detail := range map[string]*protocol.ToolCallDetail{
		"with its command": {Type: protocol.ToolDetailShell, Command: command},
		"with its title":   {Type: protocol.ToolDetailUnknown},
		"without detail":   nil,
	} {
		t.Run(name, func(t *testing.T) {
			p := newSecretProbe(t)
			p.sink.OnToolCallStart("call-1", command, detail)
			p.sink.OnToolCallUpdate("call-1", protocol.ToolCallCompleted, detail)
			p.hides(`"toolName":"deploy --token ` + marker)
		})
	}
	t.Run("while it is written", func(t *testing.T) {
		p := newSecretProbe(t)
		p.sink.OnToolInput("call-1", command, fileDetail(""), "text")
		p.hides(marker)
	})
	t.Run("waits for approval", func(t *testing.T) {
		p := newSecretProbe(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = p.mgr.requestPermission(ctx, p.sink.la, p.sink, protocol.SessionModeDefault, protocol.SessionPermissionRequest{ID: "ask", ToolName: command, Command: command})
		}()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if snap, _ := p.mgr.Get(p.sink.sessionID); len(snap.PendingPermissions) > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("no request")
			}
			time.Sleep(time.Millisecond)
		}
		snap, _ := p.mgr.Get(p.sink.sessionID)
		if b, _ := json.Marshal(snap); strings.Contains(string(b), shownSecret) || !strings.Contains(snap.AttentionReason, marker) {
			t.Errorf("the session says %s", b)
		}
		cancel()
		<-done
		p.hides("")
	})
	t.Run("goes on in the background", func(t *testing.T) {
		p := newSecretProbe(t)
		r := &sessionReporter{m: p.mgr, sessionID: p.sink.sessionID, provider: "scripted"}
		r.OnBackgroundWork([]providers.BackgroundWorkInput{{ID: "bg", Description: command, Command: command}})
		p.hides(marker)
	})
	t.Run("in a subagent", func(t *testing.T) {
		p := newSecretProbe(t)
		r := &sessionReporter{m: p.mgr, sessionID: p.sink.sessionID, provider: "scripted"}
		item := protocol.TimelineItem{Type: protocol.TimelineToolCall, ID: "c", CallID: "c", ToolName: command, ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command, Output: shownSecret}}
		r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Title: command, Description: command})
		r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentTimeline, ID: "sub", Item: &item})
		r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentTimeline, ID: "sub", Item: &protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "m", Text: "It is " + shownSecret}})
		p.hides(marker)
		if item.ToolName != command || item.Detail.Output != shownSecret {
			t.Error("masking changed the provider's own copy")
		}
	})
	t.Run("in an imported conversation", func(t *testing.T) {
		items := maskHistory(secrets.NewRedactor(map[string]string{"API_TOKEN": shownSecret}), []protocol.TimelineItem{
			{Type: protocol.TimelineUserMessage, Text: "use " + shownSecret},
			{Type: protocol.TimelineToolCall, ToolName: command, Detail: &protocol.ToolCallDetail{Command: command}},
		})
		if b, _ := json.Marshal(items[1]); strings.Contains(string(b), shownSecret) || !strings.Contains(items[0].Text, shownSecret) {
			t.Errorf("imported as %+v", items)
		}
	})
}

func TestLongCallNameIsKeptOnce(t *testing.T) {
	red := secrets.NewRedactor(map[string]string{"API_TOKEN": shownSecret})
	// The secret lies across the byte at which the name is cut.
	for _, before := range []int{maxCallName - len(shownSecret) + 1, maxCallName - 5, maxCallName - 1, maxCallName} {
		script := strings.Repeat("x", before-1) + " " + shownSecret + strings.Repeat(" more", 2000)
		name := callName(red, script, red.RedactDetail(&protocol.ToolCallDetail{Command: script}))
		if len(name) > maxCallName+len("…") || strings.Contains(name, shownSecret[:4]) {
			t.Errorf("secret at %d: a name of %d bytes that ends in %q", before, len(name), name[max(0, len(name)-40):])
		}
	}
	script := strings.Repeat("印刷", 1000)
	if name := callName(nil, "`"+script+"`", &protocol.ToolCallDetail{Command: script}); len(name) > maxCallName+len("…") || !utf8.ValidString(name) {
		t.Errorf("a name of %d bytes", len(name))
	}
	if name := callName(nil, script, &protocol.ToolCallDetail{Command: "ls"}); name != script {
		t.Error("a name that says more than the command was cut")
	}

	p := newStreamProbe(t)
	p.sink.OnToolCallStart("call-1", script, nil)
	if got := p.storedCall().Item.ToolName; got != script {
		t.Fatalf("cut to %d bytes before anything else has the text", len(got))
	}
	p.sink.OnToolCallUpdate("call-1", protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: script})
	if got := p.storedCall().Item; len(got.ToolName) > maxCallName+len("…") || got.Detail.Command != script {
		t.Fatalf("a name of %d bytes and a command of %d", len(got.ToolName), len(got.Detail.Command))
	}
}
