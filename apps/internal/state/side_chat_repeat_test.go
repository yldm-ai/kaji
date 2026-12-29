package state

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// sideChatRecorder is a surfaceDaemon that keeps the requests for side chats, and closes the connection instead of answering one while lose is set.
type sideChatRecorder struct {
	*surfaceDaemon
	lose bool

	mu    sync.Mutex
	asked []protocol.SideChatCreateRequest
}

func (d *sideChatRecorder) Write(ctx context.Context, kind websocket.MessageType, data []byte) error {
	var env protocol.Envelope
	var sm protocol.SessionMessage
	if kind != websocket.MessageText || json.Unmarshal(data, &env) != nil || env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &sm) != nil || sm.Type != protocol.MsgSessionSideChatCreateReq {
		return d.surfaceDaemon.Write(ctx, kind, data)
	}
	var req protocol.SideChatCreateRequest
	if err := json.Unmarshal(sm.Data, &req); err != nil {
		return err
	}
	d.mu.Lock()
	d.asked = append(d.asked, req)
	d.mu.Unlock()
	if d.lose {
		return d.Close(websocket.StatusGoingAway, "")
	}
	return d.surfaceDaemon.Write(ctx, kind, data)
}

func (d *sideChatRecorder) requests() []protocol.SideChatCreateRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]protocol.SideChatCreateRequest(nil), d.asked...)
}

// A question whose answer got lost is back in the composer. Sent again as it is, it has the ID it had, so that the daemon starts no second side chat; any other question has its own.
func TestLostSideChatQuestionKeepsItsID(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	connect := func(lose bool) *sideChatRecorder {
		t.Helper()
		d := &sideChatRecorder{lose: lose, surfaceDaemon: &surfaceDaemon{toClient: make(chan []byte, 64), frames: make(chan []byte), done: make(chan struct{}), fails: map[string]string{}, held: map[string]chan struct{}{}, asked: map[string]int{}, files: map[string]string{}, watched: map[string]string{}, prompts: map[string][]string{}, replies: map[string]any{}}}
		d.reply(protocol.MsgSessionSideChatCreateReq, protocol.SideChatCreateResponse{Session: protocol.SessionSnapshot{ID: "side", WorkspaceID: "a", SideChatOf: "session-a"}})
		cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return d, nil }}, client.EventHandlers{})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		s.mu.Lock()
		s.client = cl
		s.mu.Unlock()
		return d
	}
	s.SelectWorkspace("a")
	s.SelectedSessionID.Set("session-a")
	app.Settle()
	draft := func() ComposerDraftEntry { return s.Chat.Draft(s.Chat.SessionDraftKey("session-a")) }
	files := []protocol.SessionAttachment{{Type: "file", Name: "lexer.go", Path: "lexer.go"}}

	lost := connect(true)
	s.StartSideChat("session-a", "which test is flaky?", files)
	app.WaitUntil(5*time.Second, func() bool { return draft().Text == "/side which test is flaky?" })
	if len(lost.requests()) != 1 || lost.requests()[0].ClientMessageID == "" {
		t.Fatalf("asked %+v", lost.requests())
	}

	back := connect(false)
	again := draft()
	for i, ask := range []func(){
		func() { s.StartSideChat("session-a", "what does it do?", nil) },
		func() {
			s.PendingAttachments.Set(again.Attachments)
			s.handleSlashCommand(again.Text)
		},
		func() { s.StartSideChat("session-a", "which test is flaky?", files) },
	} {
		ask()
		app.WaitUntil(5*time.Second, func() bool { return len(back.requests()) == i+1 && s.SideChatID.GetUntracked() == "side" })
		s.SideChatID.Set("")
		app.Settle()
	}
	got, first := back.requests(), lost.requests()[0].ClientMessageID
	if got[0].ClientMessageID == first || got[1].ClientMessageID != first || got[2].ClientMessageID == first || got[2].ClientMessageID == "" {
		t.Fatalf("the lost question had the ID %s, then came %+v", first, got)
	}
}
