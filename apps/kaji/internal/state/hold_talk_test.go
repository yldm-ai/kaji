//go:build ((darwin && !ios) || (linux && !android) || windows) && (amd64 || arm64)

package state

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// TestHeldMessage holds the microphone. Nothing reaches the draft before it is let go, and then the message goes, waits to be edited, or is gone.
func TestHeldMessage(t *testing.T) {
	for _, tt := range []struct {
		name  string
		end   func(s *AppState)
		draft string
		sent  int
	}{
		{name: "sent", end: func(s *AppState) { s.Talk.Release(s.Scope, false) }, draft: "Draft run the tests", sent: 1},
		{name: "edited", end: func(s *AppState) { s.Talk.Release(s.Scope, true) }, draft: "Draft run the tests"},
		{name: "canceled", end: func(s *AppState) { s.Talk.Cancel() }, draft: "Draft"},
		{name: "composer closed", end: (*AppState).EndDictation, draft: "Draft"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, s := startDictationApp(t)
			s.VoiceModeEnabled.Set(true)
			sent := 0
			if !s.Talk.Begin(s.Scope, func() { sent++ }) || s.Talk.Begin(s.Scope, nil) {
				t.Fatal("it does not listen once")
			}
			app.Settle()
			app.HearSpeech("run the", false)
			app.Settle()
			if got, words := s.ComposerDraft.GetUntracked(), s.Talk.Words.GetUntracked(); got != "Draft" || words != "run the" {
				t.Fatalf("while the microphone is held the draft is %q and the words are %q", got, words)
			}
			app.HearSpeech("run the tests", false)
			tt.end(s)
			app.Settle()
			if got := s.ComposerDraft.GetUntracked(); got != tt.draft || sent != tt.sent {
				t.Errorf("the draft is %q and was sent %d times, want %q and %d", got, sent, tt.draft, tt.sent)
			}
			if s.Talk.Phase.GetUntracked() != "" || s.VoiceRecording.GetUntracked() || app.Speech != nil {
				t.Error("the microphone is still on")
			}
		})
	}
}

// TestHeldMessageGoesOnListening has the engine stop by itself while the microphone is held.
func TestHeldMessageGoesOnListening(t *testing.T) {
	app, s := startDictationApp(t)
	sent := 0
	s.Talk.Begin(s.Scope, func() { sent++ })
	app.Settle()
	app.HearSpeech("run the tests", true)
	app.Settle()
	if app.Speech == nil || s.Talk.Phase.GetUntracked() != TalkHeld || sent != 0 {
		t.Fatalf("listening %v, phase %q, sent %d", app.Speech != nil, s.Talk.Phase.GetUntracked(), sent)
	}
	app.HearSpeech("and commit", false)
	s.Talk.Release(s.Scope, false)
	app.Settle()
	if got := s.ComposerDraft.GetUntracked(); got != "Draft run the tests and commit" || sent != 1 {
		t.Fatalf("sent %q %d times", got, sent)
	}
}

// TestHeldMessageFromTheHost takes the last words from the daemon after the microphone was let go. One it could not finish waits in the draft.
func TestHeldMessageFromTheHost(t *testing.T) {
	for _, tt := range []struct {
		name  string
		err   error
		draft string
		sent  int
	}{
		{name: "sent", draft: "Draft run the tests", sent: 1},
		{name: "broke off", err: errors.New("lost"), draft: "Draft run the"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, s := startDictationApp(t)
			sent := 0
			s.Talk.Phase.Set(TalkHeld)
			s.Talk.send = func() { sent++ }
			draft := s.newDictationDraft()
			s.partialTranscript(draft, "run the")
			s.Talk.Phase.Set(TalkEnding)
			s.finishTranscript(draft, "run the tests", tt.err)
			app.Settle()
			if got := s.ComposerDraft.GetUntracked(); got != tt.draft || sent != tt.sent || s.Talk.Phase.GetUntracked() != "" {
				t.Fatalf("the draft is %q and was sent %d times, want %q and %d", got, sent, tt.draft, tt.sent)
			}
		})
	}
}

// TestHeldMessageWithoutARecognizer lets go of a microphone nothing listens to.
func TestHeldMessageWithoutARecognizer(t *testing.T) {
	app, s := startDictationApp(t)
	app.SetEnvironment(core.Environment{Idiom: core.IdiomPhone})
	app.Settle()
	if s.Talk.Begin(s.Scope, func() { t.Error("sent") }) {
		t.Fatal("it says that it listens")
	}
	if s.Talk.Phase.GetUntracked() != "" {
		t.Fatal("the message is still open")
	}
}
