//go:build !js

package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// heard lists the messages about other sessions that wait for the lead, whose own turn goes on.
func (f *farHosts) heard() (texts []string) {
	snap, _ := f.here.sessions.Get(f.lead)
	for _, q := range snap.QueuedMessages {
		if q.Source != nil && q.Source.Kind == protocol.SessionMessageKindNotification {
			texts = append(texts, q.Text)
		}
	}
	return texts
}

func (f *farHosts) waitHeard(t *testing.T, n int) []string {
	t.Helper()
	waitFor(t, 40*time.Second, "the lead to hear of it", func() bool { return len(f.heard()) >= n })
	time.Sleep(300 * time.Millisecond)
	got := f.heard()
	if len(got) != n {
		t.Fatalf("the lead heard %d times, want %d: %q", len(got), n, got)
	}
	return got
}

func (f *farHosts) startWith(t *testing.T, args map[string]any) string {
	t.Helper()
	all := map[string]any{"server_id": f.host, "workspaceId": f.workspace, "provider": "demo", "modeId": "default", "title": "Alpha"}
	for k, v := range args {
		all[k] = v
	}
	text, ok := f.call(t, "create_session", all)
	var made protocol.SessionSnapshot
	if err := json.Unmarshal([]byte(text), &made); !ok || err != nil || made.ID == "" {
		t.Fatalf("create_session: %s (%v)", text, err)
	}
	return made.ID
}

func (f *farHosts) done(id string) bool {
	snap, _ := f.there.sessions.Get(id)
	return snap.LastSequence > 0 && !protocol.SessionWorking(snap)
}

func TestALeadHearsOfASubagentOnAnotherComputer(t *testing.T) {
	t.Run("its end, and that of a follow-up", func(t *testing.T) {
		f := startFarHosts(t)
		id := f.startWith(t, map[string]any{"initialPrompt": "Hello"})
		if got := f.waitHeard(t, 1)[0]; !strings.Contains(got, id) || !strings.Contains(got, "(Alpha) finished.") || !strings.Contains(got, "<session-response>") {
			t.Fatalf("the lead heard %q", got)
		}
		if text, ok := f.call(t, "send_session_message", map[string]any{"server_id": f.host, "session_id": id, "text": "Hello again"}); !ok {
			t.Fatal(text)
		}
		f.waitHeard(t, 2)
	})
	t.Run("nothing when it asked for that", func(t *testing.T) {
		f := startFarHosts(t)
		id := f.startWith(t, map[string]any{"initialPrompt": "Hello", "notifyOnFinish": false})
		waitFor(t, 20*time.Second, "the subagent to be done", func() bool { return f.done(id) })
		time.Sleep(time.Second)
		if got := f.heard(); len(got) != 0 {
			t.Fatalf("the lead heard %q", got)
		}
	})
	t.Run("not again what it waited for", func(t *testing.T) {
		f := startFarHosts(t)
		id := f.startWith(t, map[string]any{"initialPrompt": "Hello"})
		if text, ok := f.call(t, "wait_for_session", map[string]any{"server_id": f.host, "session_id": id, "timeout_ms": 20000}); !ok || !strings.Contains(text, `"lastMessage"`) {
			t.Fatal(text)
		}
		time.Sleep(time.Second)
		if got := f.heard(); len(got) != 0 {
			t.Fatalf("the lead heard %q", got)
		}
	})
	t.Run("nothing of its own stop", func(t *testing.T) {
		f := startFarHosts(t)
		id := f.startSubagent(t, "Alpha")
		if text, ok := f.call(t, "stop_session", map[string]any{"server_id": "Studio", "session_id": id}); !ok {
			t.Fatal(text)
		}
		waitFor(t, 10*time.Second, "the subagent to stop", func() bool { return !f.works(id) })
		time.Sleep(time.Second)
		if got := f.heard(); len(got) != 0 {
			t.Fatalf("the lead heard %q", got)
		}
	})
	t.Run("that the user stopped it there", func(t *testing.T) {
		f := startFarHosts(t)
		id := f.startSubagent(t, "Alpha")
		if err := f.thereCl.AbortSession(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		if got := f.waitHeard(t, 1)[0]; !strings.Contains(got, "was canceled") {
			t.Fatalf("the lead heard %q", got)
		}
	})
	t.Run("the end of what the user made of it there", func(t *testing.T) {
		f := startFarHosts(t)
		id := f.startSubagent(t, "Alpha")
		f.takeOver(t, id)
		time.Sleep(2 * time.Second)
		if got := f.heard(); len(got) != 0 {
			t.Fatalf("the lead heard %q while it goes on", got)
		}
		if err := f.thereCl.AbortSession(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		f.waitHeard(t, 1)
	})
	t.Run("its end after a stop that did not reach it", func(t *testing.T) {
		f := startFarHosts(t)
		id := f.startSubagent(t, "Alpha")
		f.gate.set(false)
		waitFor(t, 10*time.Second, "the link to be lost", func() bool { _, _, err := f.here.conn.links.Client(f.host); return err != nil })
		if text, ok := f.call(t, "stop_session", map[string]any{"server_id": "Studio", "session_id": id}); ok {
			t.Fatalf("stopped without a link: %s", text)
		}
		f.gate.set(true)
		waitFor(t, 20*time.Second, "the link", func() bool { _, _, err := f.here.conn.links.Client(f.host); return err == nil })
		if err := f.thereCl.AbortSession(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		f.waitHeard(t, 1)
	})
	t.Run("its end while the link was down", func(t *testing.T) {
		f := startFarHosts(t)
		id := f.startSubagent(t, "Alpha")
		f.gate.set(false)
		waitFor(t, 10*time.Second, "the link to be lost", func() bool { _, _, err := f.here.conn.links.Client(f.host); return err != nil })
		if err := f.thereCl.AbortSession(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 10*time.Second, "the subagent to stop", func() bool { return !f.works(id) })
		if got := f.heard(); len(got) != 0 {
			t.Fatalf("the lead heard %q without a link", got)
		}
		f.gate.set(true)
		f.waitHeard(t, 1)
	})
}

// A lead hears of the end wherever Kaji put the session.
func TestALeadHearsOfAPlacedSubagent(t *testing.T) {
	for name, cpu := range map[string][2]int64{"on the other host": {70, 5}, "on its own": {5, 70}} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			here, there, _ := newPlacedHosts(t, ctx, 4)
			here.cpu.Store(cpu[0])
			there.cpu.Store(cpu[1])
			here.conn.placer.Refresh(ctx)
			lead, err := here.sessions.Create(protocol.CreateSessionRequest{Cwd: here.repo, Config: protocol.SessionConfig{Provider: "demo", Mode: "default"}, Prompt: hangs})
			if err != nil {
				t.Fatal(err)
			}
			f := &farHosts{here: here.Daemon, lead: lead.ID}
			if f.mcp, err = connectSessionMCP(ctx, "http://"+here.Addr()+"/mcp/sessions?callerSessionId="+lead.ID, here.sessions.SessionToken(lead.ID)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { f.mcp.Close() })
			text, ok := f.call(t, "create_session", map[string]any{"server_id": "auto", "modeId": "default", "initialPrompt": "Hello"})
			if !ok {
				t.Fatal(text)
			}
			if far := !strings.Contains(text, `"host": "this host"`); far != (cpu[1] < cpu[0]) {
				t.Fatalf("placed: %s", text)
			}
			if got := f.waitHeard(t, 1)[0]; !strings.Contains(got, "finished.") {
				t.Fatalf("the lead heard %q", got)
			}
		})
	}
}
