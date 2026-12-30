package state

import (
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
)

// The phases of a HoldTalk: the microphone is held, or was let go while the last words are still being recognized.
const (
	TalkHeld   = "held"
	TalkEnding = "ending"
)

// errNoRecognizer ends a message that nothing recognizes, which the user has been told.
var errNoRecognizer = errors.New("nothing recognizes speech")

// HoldTalk is something said while the microphone is held. Its words stay out of the draft until the user lets go, and then whoever began it takes them, or they are dropped. It listens with the engine dictation uses.
type HoldTalk struct {
	app *AppState
	// Phase is TalkHeld or TalkEnding, "" while nobody talks, and Words what was heard so far.
	Phase, Words *core.Signal[string]
	// said is what recordings heard that ended while the microphone was still held.
	said string
	// edit says that the words are not to go as they are, as the user asked or because the recognition broke off.
	edit bool
	take func(words string, edit bool)
}

func newHoldTalk(cx *core.Scope, app *AppState) *HoldTalk {
	return &HoldTalk{app: app, Phase: core.NewSignal(cx, ""), Words: core.NewSignal(cx, "")}
}

// Begin listens until Release or Cancel and reports whether it does. take gets the words, if any were heard, and whether the user wants to edit them first. The microphone leaves the mode of a voice conversation for it.
func (t *HoldTalk) Begin(cx *core.Scope, take func(words string, edit bool)) bool {
	s := t.app
	if t.Phase.GetUntracked() != "" || s.VoiceRecording.GetUntracked() {
		return false
	}
	s.VoiceModeEnabled.Set(false)
	t.said, t.edit, t.take = "", false, take
	t.Words.Set("")
	t.Phase.Set(TalkHeld)
	s.ToggleVoiceDictation(cx)
	if !s.VoiceRecording.GetUntracked() {
		t.reset()
		return false
	}
	return true
}

// Release lets go of the microphone. The words are handed over once the last of them are recognized.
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

// Cancel drops what was said.
func (t *HoldTalk) Cancel() {
	if t.Phase.GetUntracked() != "" {
		t.app.cancelRecording()
	}
}

func (t *HoldTalk) reset() {
	t.said, t.take = "", nil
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

// finish hands the words over.
func (t *HoldTalk) finish() {
	words, edit, take := strings.TrimSpace(t.Words.GetUntracked()), t.edit, t.take
	t.reset()
	if words != "" && take != nil {
		take(words, edit)
	}
}

// AppendDictated puts words behind the draft of the composer on screen. They began when the recording did.
func (s *AppState) AppendDictated(words string) {
	s.editDraft(joinDictated(s.ComposerDraft.GetUntracked(), words))
}
