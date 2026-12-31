package state

import (
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestASteerOfADroppedConnection steers while the connection is down, from the main chat, from the split and by the command. The message shows as waiting at once, and joins the turn once the daemon is back, and only once.
func TestASteerOfADroppedConnection(t *testing.T) {
	for name, send := range map[string]func(*AppState){
		"main":    func(s *AppState) { s.dispatchPrompt("use the other key", nil, true, sendSteer) },
		"split":   func(s *AppState) { s.sendSplitPrompt("use the other key", sendSteer) },
		"command": func(s *AppState) { s.SteerActiveSession("use the other key") },
	} {
		// A daemon that would deliver it twice has not got it yet.
		for _, features := range []protocol.ServerFeatures{{IdempotentSteer: true}, {}} {
			t.Run(fmt.Sprintf("%s idempotent %t", name, features.IdempotentSteer), func(t *testing.T) {
				s, d, q := newPromptTestStateOn(t, features)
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
				if got := s.Outbox.ForSession("se-1"); len(got) != 1 || got[0].Text != "use the other key" {
					t.Fatalf("%+v waits in sight", got)
				}
				next := connectPromptDaemon(t, s, features)
				s.Outbox.Flush("local")
				q.drainUntil(t, "a request", func() bool { return len(next.requests) > 0 })
				var req protocol.SteerSessionRequest
				sm := next.next(t, &req)
				if sm.Type != protocol.MsgSessionSteerReq || req.SessionID != "se-1" || req.Text != "use the other key" {
					t.Fatalf("sent %s %+v", sm.Type, req)
				}
				next.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
				q.drainUntil(t, "an empty outbox", func() bool { return len(s.Outbox.hostEntries("local")) == 0 })
				next.sentNothing(t)
			})
		}
	}
}

// TestASteerWhoseReplyWasLost drops the connection after the daemon got the steer, so the app cannot know whether it was delivered.
func TestASteerWhoseReplyWasLost(t *testing.T) {
	steer := func(t *testing.T, features protocol.ServerFeatures) (*AppState, *postQueue, protocol.SteerSessionRequest) {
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
		return s, q, first
	}

	t.Run("waits in sight and goes out again under its ID", func(t *testing.T) {
		features := protocol.ServerFeatures{IdempotentSteer: true}
		s, q, first := steer(t, features)
		q.drainUntil(t, "the message in the outbox", func() bool { return len(s.Outbox.ForSession("se-1")) == 1 })
		// A message written after it goes out behind it.
		s.dispatchPrompt("then test it", nil, true, sendForeground)
		d := connectPromptDaemon(t, s, features)
		s.Outbox.Flush("local")
		q.drainUntil(t, "a request", func() bool { return len(d.requests) > 0 })
		var again protocol.SteerSessionRequest
		sm := d.next(t, &again)
		if sm.Type != protocol.MsgSessionSteerReq || again != first {
			t.Fatalf("sent %s %+v after %+v", sm.Type, again, first)
		}
		d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
		var behind protocol.SendSessionMessageRequest
		if sm = d.next(t, &behind); sm.Type != protocol.MsgSendSessionMsgReq || behind.Text != "then test it" {
			t.Fatalf("sent %s %+v behind the steer", sm.Type, behind)
		}
		d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
		q.drainUntil(t, "an empty outbox", func() bool { return len(s.Outbox.hostEntries("local")) == 0 })
	})

	t.Run("shows once when the daemon has it", func(t *testing.T) {
		for name, arrive := range map[string]func(*AppState, string){
			"in the turn": func(s *AppState, id string) {
				s.TimelineSignal("se-1").Set([]protocol.TimelineRow{{SessionID: "se-1", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "steer-" + id, Text: "[Steer] use the other key"}}})
			},
			"in the queue": func(s *AppState, id string) {
				s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", QueuedMessages: []protocol.QueuedMessage{{ID: "q-1", Text: "use the other key", ClientMessageID: id}}}})
			},
		} {
			t.Run(name, func(t *testing.T) {
				s, q, first := steer(t, protocol.ServerFeatures{IdempotentSteer: true})
				q.drainUntil(t, "the message in the outbox", func() bool { return len(s.Outbox.ForComposer()) == 1 })
				arrive(s, first.ClientMessageID)
				if a, b := len(s.Outbox.ForComposer()), len(s.Outbox.ForSession("se-1")); a+b != 0 {
					t.Fatalf("the conversation has it, and the composer shows %d and the split %d more", a, b)
				}
			})
		}
	})

	t.Run("comes back when the daemon would deliver it twice", func(t *testing.T) {
		s, q, _ := steer(t, protocol.ServerFeatures{})
		q.drainUntil(t, "the draft", func() bool { return s.ComposerDraft.GetUntracked() == "use the other key" })
		d := connectPromptDaemon(t, s, protocol.ServerFeatures{})
		s.Outbox.Flush("local")
		q.drain()
		d.sentNothing(t)
		if n := len(s.Outbox.hostEntries("local")); n != 0 {
			t.Fatalf("%d messages wait to be sent", n)
		}
	})
}
