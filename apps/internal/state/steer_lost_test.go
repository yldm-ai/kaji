package state

import (
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestASteerOfADroppedConnection sends a steer while the connection is down, from the main chat and from the split. It still joins the turn once the daemon is back, and does not wait behind it as a message.
func TestASteerOfADroppedConnection(t *testing.T) {
	for name, send := range map[string]func(*AppState){
		"main":  func(s *AppState) { s.dispatchPrompt("use the other key", nil, true, sendSteer) },
		"split": func(s *AppState) { s.sendSplitPrompt("use the other key", sendSteer) },
	} {
		t.Run(name, func(t *testing.T) {
			features := protocol.ServerFeatures{IdempotentSteer: true}
			s, d, _ := newPromptTestStateOn(t, features)
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusRunning}})
			s.SplitSessionID.Set("se-1")
			s.SplitPane.Set(PaneSessionChat)
			cl := s.Client()
			_ = d.Close(websocket.StatusNormalClosure, "")
			for end := time.Now().Add(5 * time.Second); cl.Connected(); time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("the connection is still up")
				}
			}
			send(s)
			if n := len(s.Outbox.EntriesOf("local")); n != 0 {
				t.Fatalf("%d messages wait in the outbox", n)
			}
			next := connectPromptDaemon(t, s, features)
			var req protocol.SteerSessionRequest
			sm := next.next(t, &req)
			if sm.Type != protocol.MsgSessionSteerReq || req.SessionID != "se-1" || req.Text != "use the other key" {
				t.Fatalf("sent %s %+v", sm.Type, req)
			}
			next.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
		})
	}
}

// TestASteerWhoseReplyWasLost drops the connection after the daemon got the steer, so the app cannot know whether it was delivered.
func TestASteerWhoseReplyWasLost(t *testing.T) {
	steer := func(t *testing.T, features protocol.ServerFeatures) (*AppState, *promptDaemon, *postQueue, protocol.SteerSessionRequest) {
		t.Helper()
		s, d, q := newPromptTestStateOn(t, features)
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusRunning}})
		s.ComposerDraft.Set("use the other key")
		s.dispatchPrompt("use the other key", nil, true, sendSteer)
		s.ComposerDraft.Set("")
		var first protocol.SteerSessionRequest
		if sm := d.next(t, &first); sm.Type != protocol.MsgSessionSteerReq || first.Text != "use the other key" || first.ClientMessageID == "" {
			t.Fatalf("sent %s %+v", sm.Type, first)
		}
		_ = d.Close(websocket.StatusNormalClosure, "")
		return s, connectPromptDaemon(t, s, features), q, first
	}

	t.Run("goes out again under its ID", func(t *testing.T) {
		_, d, _, first := steer(t, protocol.ServerFeatures{IdempotentSteer: true})
		var again protocol.SteerSessionRequest
		sm := d.next(t, &again)
		if sm.Type != protocol.MsgSessionSteerReq || again != first {
			t.Fatalf("sent %s %+v after %+v", sm.Type, again, first)
		}
		d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
	})

	t.Run("comes back when the daemon would deliver it twice", func(t *testing.T) {
		s, d, q, _ := steer(t, protocol.ServerFeatures{})
		q.drainUntil(t, "the draft", func() bool { return s.ComposerDraft.GetUntracked() == "use the other key" })
		select {
		case sm := <-d.requests:
			t.Fatalf("sent %s", sm.Type)
		case <-time.After(200 * time.Millisecond):
		}
		if n := len(s.Outbox.hostEntries("local")); n != 0 {
			t.Fatalf("%d messages wait to be sent", n)
		}
	})
}
