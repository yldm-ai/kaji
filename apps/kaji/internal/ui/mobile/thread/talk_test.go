//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSendsAHeldMessage holds the microphone, speaks and lets go: at once the message goes, on a button of the card it takes that way.
func TestPhoneSendsAHeldMessage(t *testing.T) {
	h := newRecordingHost(t)
	s := startPhoneOn(t, h.url, core.Environment{Locale: "en", Speech: true}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.WaitUntil(10*time.Second, func() bool { return s.state.Client() != nil })
	h.answer(protocol.MsgSendSessionMsgReq, protocol.SessionSnapshot{ID: "a", WorkspaceID: "w", Provider: "claude", Status: protocol.SessionStatusRunning})
	s.Settle()
	// hold speaks and lets go at the button to, or where the finger is.
	hold := func(words, to string) {
		t.Helper()
		mic := s.Find("id:composer-mic").WindowFrame()
		at := core.Point{X: mic.Size.Width / 2, Y: mic.Size.Height / 2}
		f := s.Touch("id:composer-mic", at)
		f.Hold(600 * time.Millisecond)
		s.WaitFor("id:composer-talk", 3*time.Second)
		s.HearSpeech(words, false)
		s.Settle()
		if got := s.Find("id:composer-talk-words").Text; got != words {
			t.Errorf("the card shows %q, want %q", got, words)
		}
		if got := s.state.ComposerDraft.GetUntracked(); got != "" {
			t.Errorf("the draft has %q while the microphone is held", got)
		}
		fitsPhone(t, s, 390)
		if to != "" {
			// The microphone may stand elsewhere now than when the finger went down on it.
			b := s.Find("id:" + to).WindowFrame()
			f.Move(core.Point{X: b.Origin.X + b.Size.Width/2 - mic.Origin.X, Y: b.Origin.Y + b.Size.Height/2 - mic.Origin.Y})
			s.Settle()
			if !s.Find("id:" + to).Props.Pressed {
				t.Errorf("%s does not say that it is chosen", to)
			}
		}
		f.Lift()
		s.WaitForGone("id:composer-talk", 3*time.Second)
	}

	hold("never mind", "composer-talk-cancel")
	if got := s.state.ComposerDraft.GetUntracked(); got != "" || s.state.VoiceRecording.GetUntracked() {
		t.Fatalf("a canceled message left %q", got)
	}
	hold("run the tests", "")
	s.WaitUntil(3*time.Second, func() bool { return h.count(protocol.MsgSendSessionMsgReq) == 1 })
	var sent protocol.SendSessionMessageRequest
	h.last(t, protocol.MsgSendSessionMsgReq, &sent)
	if sent.Text != "run the tests" {
		t.Fatalf("sent %q", sent.Text)
	}
	hold("commit it to a new branch", "composer-talk-edit")
	s.Settle()
	if got := s.state.ComposerDraft.GetUntracked(); got != "commit it to a new branch" || h.count(protocol.MsgSendSessionMsgReq) != 1 {
		t.Fatalf("the message to edit is %q", got)
	}
}

// TestPhoneHeldMessageOutlivesTheTouch has the system take the touch away, as its question for the microphone does. The buttons of the card end the message then.
func TestPhoneHeldMessageOutlivesTheTouch(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en", Speech: true}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	f := s.Touch("id:composer-mic", core.Point{X: 20, Y: 20})
	f.Hold(600 * time.Millisecond)
	f.Cancel()
	s.HearSpeech("run the tests", false)
	s.Settle()
	if s.state.Talk.Phase.GetUntracked() != state.TalkHeld {
		t.Fatal("the message ended with the touch")
	}
	s.Press("id:composer-talk-edit")
	s.WaitForGone("id:composer-talk", 3*time.Second)
	if got := s.state.ComposerDraft.GetUntracked(); got != "run the tests" {
		t.Fatalf("the draft is %q", got)
	}
}

func TestPhoneDictationSurvivesOpeningTheComposer(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "zh-Hans", Speech: true}, core.Size{Width: 414, Height: 896}, loginTurn(), PhoneView)
	s.Press("id:composer-mic")
	s.HearSpeech("今", false)
	s.Settle()
	if !s.state.VoiceRecording.GetUntracked() || !s.Exists("id:composer-mic") {
		t.Fatal("the first partial result stopped dictation when the composer expanded")
	}
	const sentence = "今天下午开会"
	s.HearSpeech(sentence, true)
	s.Settle()
	if got := s.Find("id:session-composer-input").Text; got != sentence {
		t.Fatalf("got %q, want the complete sentence %q", got, sentence)
	}
	if s.state.VoiceRecording.GetUntracked() {
		t.Fatal("dictation is still running after the final result")
	}
}

func TestPhoneStopsDictationFromTheExpandedComposer(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en", Speech: true}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.Press("id:composer-mic")
	s.HearSpeech("check", false)
	s.Settle()
	s.HearSpeech("check the logs", false)
	s.Settle()
	s.Press("id:composer-mic")
	s.Settle()
	if s.state.VoiceRecording.GetUntracked() || s.state.ComposerDraft.GetUntracked() != "check the logs" {
		t.Fatal("tapping the replacement microphone should stop dictation and keep the latest words in the draft")
	}
}

// TestPhoneOpensTheVoiceConversation finds it beside what can be added to a message.
func TestPhoneOpensTheVoiceConversation(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.Press("id:composer-add")
	s.WaitFor("id:composer-voice", 3*time.Second)
	s.Press("id:composer-voice")
	s.Settle()
	if !s.state.VoiceOverlayOpen.GetUntracked() {
		t.Fatal("the voice conversation does not open")
	}
}
