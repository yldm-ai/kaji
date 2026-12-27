package state

import (
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// The phases of a HoldTalk: the microphone is held, or was let go while the last words are still being recognized.
const (
	TalkHeld   = "held"
	TalkEnding = "ending"
)

// errNoRecognizer ends a message that nothing recognizes, which the user has been told.
var errNoRecognizer = errors.New("nothing recognizes speech")

// HoldTalk is a message said while the microphone is held. Its words stay out of the draft until the user lets go. Then they are sent, go into the draft to be edited, or are dropped. It listens with the engine dictation uses.
type HoldTalk struct {
	app *AppState
	// Phase is TalkHeld or TalkEnding, "" while nobody talks, and Words what was heard so far.
	Phase, Words *core.Signal[string]
	// said is what recordings heard that ended while the microphone was still held.
	said string
	// edit keeps the words in the draft, as the user asked or because the recognition broke off.
	edit bool
	send func()
}

func newHoldTalk(cx *core.Scope, app *AppState) *HoldTalk {
	return &HoldTalk{app: app, Phase: core.NewSignal(cx, ""), Words: core.NewSignal(cx, "")}
}

// Begin listens until Release or Cancel and reports whether it does. send sends the draft once the words are in it. A held message ends a voice conversation that still has the microphone's mode.
func (t *HoldTalk) Begin(cx *core.Scope, send func()) bool {
	s := t.app
	if t.Phase.GetUntracked() != "" || s.VoiceRecording.GetUntracked() {
		return false
	}
	s.VoiceModeEnabled.Set(false)
	t.said, t.edit, t.send = "", false, send
	t.Words.Set("")
	t.Phase.Set(TalkHeld)
	s.ToggleVoiceDictation(cx)
	if !s.VoiceRecording.GetUntracked() {
		t.reset()
		return false
	}
	return true
}

// Release ends the message: it is sent once its last words are recognized, or waits in the draft with edit.
func (t *HoldTalk) Release(cx *core.Scope, edit bool) {
	if t.Phase.GetUntracked() != TalkHeld {
		return
	}
	t.edit = t.edit || edit
	t.Phase.Set(TalkEnding)
	if t.app.VoiceRecording.GetUntracked() {
		t.app.ToggleVoiceDictation(cx)
		return
	}
	t.finish()
}

// Cancel drops the message.
func (t *HoldTalk) Cancel() {
	if t.Phase.GetUntracked() != "" {
		t.app.cancelRecording()
	}
}

func (t *HoldTalk) reset() {
	t.said, t.send = "", nil
	t.Phase.Set("")
	t.Words.Set("")
}

// hear takes all that the running recording recognized so far.
func (t *HoldTalk) hear(text string) { t.Words.Set(joinDictated(t.said, text)) }

// ended is the end of a recording. An engine that stops by itself while the microphone is held starts again behind the words it heard.
func (t *HoldTalk) ended(err error) {
	words := t.Words.GetUntracked()
	switch {
	case t.Phase.GetUntracked() == TalkEnding:
		t.edit = t.edit || err != nil
		if words == "" && err == nil {
			t.app.NotifyInfo(locales.SpeechNotHeard(t.app.Scope))
		}
		t.finish()
	case err != nil && words == "":
		t.reset()
	case err != nil:
		t.edit = true
	case words != t.said:
		t.said = words
		t.app.Scope.Post(func() {
			if t.Phase.GetUntracked() == TalkHeld && !t.app.VoiceRecording.GetUntracked() {
				t.app.ToggleVoiceDictation(t.app.Scope)
			}
		})
	}
}

// finish puts the words behind the draft and sends it, or hands it the keyboard.
func (t *HoldTalk) finish() {
	words, edit, send := strings.TrimSpace(t.Words.GetUntracked()), t.edit, t.send
	t.reset()
	if words == "" {
		return
	}
	t.app.UpdateComposerDraft(joinDictated(t.app.ComposerDraft.GetUntracked(), words))
	if edit || send == nil {
		t.app.Shell.FocusComposer.Set(true)
		return
	}
	send()
}
