//go:build !js

package state

import (
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAppWordsItsOwnFailures has a waiting message whose workspace is gone and an app that is too large to send to a device, in Japanese.
func TestAppWordsItsOwnFailures(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	s.mu.Lock()
	s.clientHostID = s.ActiveHostID.GetUntracked()
	s.mu.Unlock()
	app.Post(func() {
		s.Scope.SetLocale("ja")
		s.Outbox.Enqueue(s.ActiveHostID.GetUntracked(), OutboxEntry{ID: "m1", WorkspaceID: "deleted", Text: "Look", Files: []OutboxFile{{Name: "photo.png", Path: "/nowhere/photo.png"}}})
	})
	app.WaitFor("text:送信待ちのメッセージを送信できませんでした: このメッセージの宛先のチャットまたはワークスペースはもうありません。", 5*time.Second)
	app.Post(func() {
		s.RemoteDesktop.InstallDeviceAPK(core.File{Name: "app.apk", Opener: func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(make([]byte, maxDeviceUploadAPKBytes+1))), nil
		}})
	})
	app.WaitFor("text:この APK は 10 MB を超えています。コンピューターで「kaji simulator install」を使ってインストールしてください。", 5*time.Second)
}

// TestAMessageShowsAsWaitingAsSoonAsTheConnectionIsLost sends from a new session and from one that exists right after the connection dropped, while the app still tries to get it back.
func TestAMessageShowsAsWaitingAsSoonAsTheConnectionIsLost(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	app.Post(func() { s.SelectWorkspace("b") })
	app.Settle()
	_ = d.Close(0, "")
	app.WaitUntil(5*time.Second, func() bool { return !s.Client().Connected() })
	app.Post(func() { s.SendPrompt("Start here") })
	app.Settle()
	if got := s.Outbox.Entries(); len(got) != 1 || got[0].Text != "Start here" || got[0].WorkspaceID != "b" {
		t.Fatalf("the message of a new session waits as %+v", got)
	}
	app.Post(func() { s.SelectSession("session-a") })
	app.Post(func() { s.SendPrompt("Go on") })
	app.Settle()
	if got := s.Outbox.Entries(); len(got) != 2 || got[1].Text != "Go on" || got[1].SessionID != "session-a" {
		t.Fatalf("the message of a session waits as %+v", got)
	}
}

// TestAMessageWaitsInSightAsSoonAsTheConnectionDrops cuts the connection before the daemon answers a message, and sends the next one without any. Both wait in the outbox, where the composer shows them and they outlive the app, and go out once and in their order when the daemon is back.
func TestAMessageWaitsInSightAsSoonAsTheConnectionDrops(t *testing.T) {
	for name, send := range map[string]func(*AppState, string){
		"main composer": func(s *AppState, text string) { s.dispatchPrompt(text, nil, true, sendForeground) },
		"split composer": func(s *AppState, text string) {
			s.SplitSessionID.Set("se-1")
			s.SplitPane.Set(PaneSessionChat)
			s.SendSplitPrompt(text)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, d, q := newPromptTestState(t)
			send(s, "one")
			var first protocol.SendSessionMessageRequest
			d.next(t, &first)
			_ = d.Close(websocket.StatusNormalClosure, "")
			q.drainUntil(t, "the first message in the outbox", func() bool { return len(s.Outbox.ForSession("se-1")) == 1 })
			s.mu.Lock()
			s.client = nil
			s.mu.Unlock()
			send(s, "two")
			if got := s.Outbox.ForSession("se-1"); len(got) != 2 || got[0].ID != first.ClientMessageID || got[1].Text != "two" {
				t.Fatalf("waiting %+v after %+v", got, first)
			}
			if len(s.Outbox.ForSession("se-2")) != 0 {
				t.Error("the messages wait in another chat too")
			}

			d = connectPromptDaemon(t, s, protocol.ServerFeatures{})
			s.Outbox.Flush("local")
			q.drainUntil(t, "a request", func() bool { return len(d.requests) > 0 })
			for _, want := range []string{"one", "two"} {
				var again protocol.SendSessionMessageRequest
				sm := d.next(t, &again)
				if again.Text != want || want == "one" && again.ClientMessageID != first.ClientMessageID {
					t.Fatalf("sent %+v, want %q", again, want)
				}
				d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
			}
			q.drainUntil(t, "an empty outbox", func() bool { return len(s.Outbox.ForSession("se-1")) == 0 })
			d.sentNothing(t)
		})
	}
}

// TestANewSessionWaitsInSightAsSoonAsTheConnectionDrops cuts the connection before the daemon answers the first message of a new session. The session opens once the daemon is back, unless it was started in the background.
func TestANewSessionWaitsInSightAsSoonAsTheConnectionDrops(t *testing.T) {
	for name, how := range map[string]sendMode{"opened": sendForeground, "in the background": sendBackground} {
		t.Run(name, func(t *testing.T) {
			s, d, q := newPromptTestState(t)
			s.SelectedWorkspaceID.Set("ws-1")
			s.SelectedSessionID.Set("")
			s.dispatchPrompt("build it", nil, true, how)
			var first protocol.CreateSessionRequest
			d.next(t, &first)
			_ = d.Close(websocket.StatusNormalClosure, "")
			q.drainUntil(t, "the message in the outbox", func() bool { return len(s.Outbox.ForComposer()) == 1 })

			d = connectPromptDaemon(t, s, protocol.ServerFeatures{})
			s.Outbox.Flush("local")
			q.drainUntil(t, "a request", func() bool { return len(d.requests) > 0 })
			var again protocol.CreateSessionRequest
			sm := d.next(t, &again)
			if again.IdempotencyKey != first.IdempotencyKey || again.Prompt != "build it" {
				t.Fatalf("sent %+v after %+v", again, first)
			}
			d.answer(sm, protocol.SessionSnapshot{ID: "se-new", WorkspaceID: "ws-1"}, "")
			q.drainUntil(t, "an empty outbox", func() bool { return len(s.Outbox.ForComposer()) == 0 })
			if opened := s.SelectedSessionID.GetUntracked() == "se-new"; opened != (how == sendForeground) {
				t.Errorf("the new session is open: %v", opened)
			}
		})
	}
}

// TestAMessageWithoutAnAnswerWaitsInSight sends over a connection that holds and does not answer: the message shows as waiting, the next one goes behind it, and each arrives once.
func TestAMessageWithoutAnAnswerWaitsInSight(t *testing.T) {
	start := func(t *testing.T) (*AppState, *promptDaemon, *postQueue, protocol.SessionMessage, protocol.SendSessionMessageRequest) {
		s, d, q := newPromptTestState(t)
		s.Outbox.showDelay = 10 * time.Millisecond
		s.dispatchPrompt("one", nil, true, sendForeground)
		s.ComposerDraft.Set("")
		var first protocol.SendSessionMessageRequest
		sm := d.next(t, &first)
		q.drainUntil(t, "the message in sight", func() bool { return len(s.Outbox.ForSession("se-1")) == 1 })
		return s, d, q, sm, first
	}

	t.Run("and arrives once", func(t *testing.T) {
		s, d, q, sm, first := start(t)
		if got := s.Outbox.ForSession("se-1")[0]; got.ID != first.ClientMessageID || got.Text != "one" {
			t.Fatalf("waiting %+v after %+v", got, first)
		}
		s.dispatchPrompt("two", nil, true, sendForeground)
		q.drain()
		d.sentNothing(t)
		d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
		q.drainUntil(t, "a request", func() bool { return len(d.requests) > 0 })
		var next protocol.SendSessionMessageRequest
		if sm = d.next(t, &next); next.Text != "two" {
			t.Fatalf("sent %+v after the first", next)
		}
		d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
		q.drainUntil(t, "an empty outbox", func() bool { return len(s.Outbox.hostEntries("local")) == 0 })
		d.sentNothing(t)
	})

	t.Run("and comes back when it is refused", func(t *testing.T) {
		s, d, q, sm, _ := start(t)
		d.answer(sm, protocol.SessionSnapshot{}, "session is archived")
		q.drainUntil(t, "the draft", func() bool { return s.ComposerDraft.GetUntracked() == "one" })
		if n := len(s.Outbox.hostEntries("local")); n != 0 {
			t.Errorf("%d messages still wait", n)
		}
	})

	t.Run("and leaves the composer when it arrived although it was withdrawn", func(t *testing.T) {
		s, d, q, sm, first := start(t)
		s.Outbox.Cancel(first.ClientMessageID)
		d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
		q.drainUntil(t, "an empty composer", func() bool { return s.ComposerDraft.GetUntracked() == "" })
	})

	t.Run("and stays withdrawn", func(t *testing.T) {
		s, d, q, _, first := start(t)
		s.Outbox.Cancel(first.ClientMessageID)
		if got := s.ComposerDraft.GetUntracked(); got != "one" {
			t.Fatalf("the composer has %q", got)
		}
		_ = d.Close(websocket.StatusNormalClosure, "")
		q.drainUntil(t, "the end of the send", func() bool { return !s.Outbox.flushing["local"] })
		if n, draft := len(s.Outbox.hostEntries("local")), s.ComposerDraft.GetUntracked(); n != 0 || draft != "one" {
			t.Errorf("%d messages wait beside the draft %q", n, draft)
		}
	})
}
