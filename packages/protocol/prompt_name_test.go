package protocol

import (
	"strings"
	"testing"
)

func TestPromptNameOf(t *testing.T) {
	for in, want := range map[string]string{"release-notes": "release-notes", "Release Notes (1)": "release-notes-1", "--a__b--": "a-b", "リリース": "", strings.Repeat("a", 47) + " b": strings.Repeat("a", 47)} {
		got := PromptNameOf(in)
		if got != want {
			t.Errorf("PromptNameOf(%q) = %q, want %q", in, got, want)
		}
		if got != "" && ValidatePromptName(got) != nil {
			t.Errorf("%q is no prompt name", got)
		}
	}
}
