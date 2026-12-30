//go:build !js

package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A session that answers a chat for a project is in no workspace, but it finds in the files of the project what was saved for it. Nothing that leaves the daemon names that.
func TestSecretsOfAProjectChatStayHidden(t *testing.T) {
	const value = "project-secret-6b1f0d9e"
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	proj, err := d.createProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.secrets.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeProject, ScopeID: proj.ID, Name: "KEY", Value: value}); err != nil {
		t.Fatal(err)
	}
	hidden := func(what string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), value) || !strings.Contains(string(b), protocol.RedactedMarker("KEY")) {
			t.Errorf("%s: %s", what, b)
		}
	}
	labels := map[string]string{"kaji.bot_chat_project": proj.ID}
	asks := protocol.SessionSnapshot{ID: "se-asks", Cwd: proj.Path, Labels: labels, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p", ToolName: "Bash", Command: "ship " + value, CreatedAt: time.Now()}}}
	hidden("what it needs", d.askedNeeds(asks))
	hidden("a text of its request", d.asked(asks).text("ship "+value))
	hidden("what the bot sends", d.botsDeps().RedactSession(asks, "ship "+value))
	hidden("the output of its check", maskOutput(d.sessionRedactor(asks))("ship "+value, false))

	events := make(chan protocol.SessionAttentionEvent, 8)
	dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{OnSessionAttention: func(ev protocol.SessionAttentionEvent) { events <- ev }})
	done := protocol.SessionSnapshot{ID: "se-done", Cwd: proj.Path, Labels: labels}
	d.dispatchSessionAttention(session.AttentionSignal{Session: done, Reason: protocol.AttentionFinished, Message: "shipped " + value})
	select {
	case ev := <-events:
		hidden("a notification", ev.Notification)
	case <-ctx.Done():
		t.Fatal("no notification came")
	}

	// The demo agent repeats what it was told in a shell call and in its reply.
	snap, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: proj.Path, Config: protocol.SessionConfig{Provider: "demo", Labels: labels}, Prompt: "echo " + value})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the turn to end", func() bool {
		now, ok := d.sessions.Get(snap.ID)
		return ok && now.Status == protocol.SessionStatusIdle && now.ActiveTurnID == "" && now.LastSequence > 1
	})
	rows, _, _, err := d.store.FetchTimeline(snap.ID, 0, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	var said []protocol.TimelineItem
	for _, r := range rows {
		if r.Item.Type != protocol.TimelineUserMessage {
			said = append(said, r.Item)
		}
	}
	hidden("its conversation", said)
}
