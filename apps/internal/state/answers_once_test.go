package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A rotated secret is given once. It shows on the page of its own bot, also when another one was open as it arrived.
func TestRotatedSecretWaitsForItsBot(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.reply(protocol.MsgBotConnectorRotateKeyReq, protocol.BotConnectorRotateKeyResponse{WebhookSecret: "the new one"})
	b.SelectBot("one")
	app.Settle()
	rotate := func() { b.RotateConnectorKey("one", "hook") }
	answerAfter(app, d, protocol.MsgBotConnectorRotateKeyReq, rotate, func() { b.SelectBot("two") })
	if got := b.RotatedWebhookSecret.GetUntracked(); got != "" {
		t.Fatalf("the page of the other bot shows the secret %q", got)
	}
	b.SelectBot("one")
	if got := b.RotatedWebhookSecret.GetUntracked(); got != "the new one" {
		t.Fatalf("back on its page the bot shows the secret %q", got)
	}
	b.SelectBot("two")
	b.SelectBot("one")
	if got := b.RotatedWebhookSecret.GetUntracked(); got != "" {
		t.Fatalf("the secret shows a second time: %q", got)
	}

	answerAfter(app, d, protocol.MsgBotConnectorRotateKeyReq, rotate, func() {})
	app.WaitUntil(5*time.Second, func() bool { return b.RotatedWebhookSecret.GetUntracked() == "the new one" })
}

// Words spoken to the voice assistant that did not reach it are in the composer they were spoken at.
func TestUnsentSpokenWordsStayInTheComposer(t *testing.T) {
	speak := func(t *testing.T) (*AppState, *promptDaemon, *postQueue) {
		t.Helper()
		s, d, q := newPromptTestState(t)
		s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
		s.VoiceModeEnabled.Set(true)
		s.Speech.UseSession.Set(true)
		return s, d, q
	}
	t.Run("assistant cannot start", func(t *testing.T) {
		s, d, q := speak(t)
		s.deliverTranscript(s.newDictationDraft(), "run the tests again")
		sm := d.next(t, new(map[string]any))
		if sm.Type != protocol.MsgVoiceSessionEnsureReq {
			t.Fatalf("sent %s", sm.Type)
		}
		d.answer(sm, protocol.SessionSnapshot{}, "no provider")
		q.drainUntil(t, "the words", func() bool { return s.ComposerDraft.GetUntracked() == "run the tests again" })
		if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseIdle {
			t.Fatalf("the phase is %q", got)
		}
	})
	t.Run("message refused", func(t *testing.T) {
		s, d, q := speak(t)
		key := s.Chat.ActiveDraftKey()
		s.deliverTranscript(s.newDictationDraft(), "run the tests again")
		d.answer(d.next(t, new(map[string]any)), protocol.SessionSnapshot{ID: "voice", WorkspaceID: "ws-1"}, "")
		sm := d.next(t, new(map[string]any))
		if sm.Type != protocol.MsgSendSessionMsgReq {
			t.Fatalf("sent %s", sm.Type)
		}
		s.SelectedSessionID.Set("se-2")
		q.drain()
		d.answer(sm, protocol.SessionSnapshot{}, "busy")
		q.drainUntil(t, "the words", func() bool { return s.Chat.Draft(key).Text == "run the tests again" })
		if got := s.ComposerDraft.GetUntracked(); got != "" {
			t.Fatalf("the composer of the other conversation holds %q", got)
		}
	})
	t.Run("no connection", func(t *testing.T) {
		s, _, _ := speak(t)
		s.mu.Lock()
		s.client = nil
		s.mu.Unlock()
		s.deliverTranscript(s.newDictationDraft(), "run the tests again")
		if got := s.ComposerDraft.GetUntracked(); got != "run the tests again" {
			t.Fatalf("the composer holds %q", got)
		}
	})
}
