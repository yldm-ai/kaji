//go:build ((darwin && !ios) || (linux && !android) || windows) && (amd64 || arm64)

package state

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// TestHeldMessage holds the microphone. Nothing reaches the draft before it is let go, and then the message goes, waits to be edited, or is gone.
func TestHeldMessage(t *testing.T) {
	for _, tt := range []struct {
		name  string
		end   func(s *AppState)
		words string
		edit  bool
	}{
		{name: "sent", end: func(s *AppState) { s.Talk.Release(s.Scope, false) }, words: "run the tests"},
		{name: "edited", end: func(s *AppState) { s.Talk.Release(s.Scope, true) }, words: "run the tests", edit: true},
		{name: "canceled", end: func(s *AppState) { s.Talk.Cancel() }},
		{name: "composer closed", end: (*AppState).EndDictation},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, s := startDictationApp(t)
			s.VoiceModeEnabled.Set(true)
			var got string
			taken, edit := 0, false
			if !s.Talk.Begin(s.Scope, func(words string, e bool) { got, edit = words, e; taken++ }) || s.Talk.Begin(s.Scope, nil) {
				t.Fatal("it does not listen once")
			}
			app.Settle()
			app.HearSpeech("run the", false)
			app.Settle()
			if words := s.Talk.Words.GetUntracked(); words != "run the" {
				t.Fatalf("while the microphone is held the words are %q", words)
			}
			app.HearSpeech("run the tests", false)
			tt.end(s)
			app.Settle()
			if got != tt.words || edit != tt.edit || taken > 1 {
				t.Errorf("%q was handed over %d times, to edit %v, want %q and %v", got, taken, edit, tt.words, tt.edit)
			}
			if draft := s.ComposerDraft.GetUntracked(); draft != "Draft" {
				t.Errorf("the draft became %q", draft)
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
	var got []string
	s.Talk.Begin(s.Scope, func(words string, _ bool) { got = append(got, words) })
	app.Settle()
	app.HearSpeech("run the tests", true)
	app.EndSpeech("")
	app.Settle()
	if app.Speech == nil || s.Talk.Phase.GetUntracked() != TalkHeld || len(got) != 0 {
		t.Fatalf("listening %v, phase %q, handed over %q", app.Speech != nil, s.Talk.Phase.GetUntracked(), got)
	}
	app.HearSpeech("and commit", false)
	s.Talk.Release(s.Scope, false)
	app.Settle()
	if !slices.Equal(got, []string{"run the tests and commit"}) {
		t.Fatalf("handed over %q", got)
	}
}

// TestHeldMessageFromTheHost takes the last words from the daemon after the microphone was let go. One it could not finish is to be edited.
func TestHeldMessageFromTheHost(t *testing.T) {
	for _, tt := range []struct {
		name  string
		err   error
		words string
	}{
		{name: "sent", words: "run the tests"},
		{name: "broke off", err: errors.New("lost"), words: "run the"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, s := startDictationApp(t)
			var got string
			var edit bool
			s.Talk.Phase.Set(TalkHeld)
			s.Talk.take = func(words string, e bool) { got, edit = words, e }
			draft := s.newDictationDraft()
			s.partialTranscript(draft, "run the")
			s.Talk.Phase.Set(TalkEnding)
			s.finishTranscript(draft, "run the tests", tt.err)
			app.Settle()
			if got != tt.words || edit != (tt.err != nil) || s.Talk.Phase.GetUntracked() != "" {
				t.Fatalf("handed over %q, to edit %v, want %q", got, edit, tt.words)
			}
		})
	}
}

// TestHeldMessageWithoutARecognizer lets go of a microphone nothing listens to.
func TestHeldMessageWithoutARecognizer(t *testing.T) {
	app, s := startDictationApp(t)
	app.SetEnvironment(core.Environment{Idiom: core.IdiomPhone})
	app.Settle()
	if s.Talk.Begin(s.Scope, func(string, bool) { t.Error("handed over") }) {
		t.Fatal("it says that it listens")
	}
	if s.Talk.Phase.GetUntracked() != "" {
		t.Fatal("the message is still open")
	}
}
