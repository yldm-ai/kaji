package state

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

func TestVisualWordsWaitInTheComposer(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.Shell = &ShellUIState{FocusComposer: core.NewSignal(s.Scope, false)}
	s.SplitSessionID.Set("se-2")
	s.SplitPane.Set(PaneSessionChat)
	s.ComposerDraft.Set("One question:\n")
	for range 2 {
		if !s.SuggestPrompt("se-1", "  Why is the parser slower? ") {
			t.Fatal("the words were not taken")
		}
	}
	if got := s.ComposerDraft.GetUntracked(); got != "One question:\n\nWhy is the parser slower?" || !s.Shell.FocusComposer.GetUntracked() {
		t.Errorf("the message box holds %q", got)
	}
	if !s.SuggestPrompt("se-2", strings.Repeat("あ", 2*suggestedPromptMax)) || utf8.RuneCountInString(s.SplitDraft.GetUntracked()) > suggestedPromptMax {
		t.Errorf("the split's message box holds %d characters", utf8.RuneCountInString(s.SplitDraft.GetUntracked()))
	}
	if s.SuggestPrompt("se-3", "elsewhere") || s.SuggestPrompt("se-1", " \n") {
		t.Error("words without a message box, or none at all, were taken")
	}
	d.sentNothing(t)
}
