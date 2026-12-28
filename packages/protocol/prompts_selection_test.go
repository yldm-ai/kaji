package protocol

import "testing"

func TestPromptUsesSelection(t *testing.T) {
	for body, want := range map[string]bool{
		"Explain:\n{{selection}}":                     true,
		"{{{ selection }}}":                           true,
		"{{#if selection}}About it{{else}}All{{/if}}": true,
		"Explain the selection of {{branch}}":         false,
		"{{selections}} {{my_selection}} {selection}": false,
	} {
		if got := (SavedPrompt{Body: body}).UsesSelection(); got != want {
			t.Errorf("UsesSelection(%q) = %v", body, got)
		}
	}
}
