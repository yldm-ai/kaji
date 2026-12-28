package protocol

import "testing"

func TestPromptFileName(t *testing.T) {
	for at, want := range map[string]string{
		"shot.png":                                 "shot.png",
		"docs/12345678-notes.txt":                  "12345678-notes.txt",
		".kaji/uploads/12345678-notes.txt":         "notes.txt",
		"/w/.kaji/uploads/123456789abc-before.png": "before.png",
		`C:\w\.kaji\uploads\12345678-notes.txt`:    "notes.txt",
		"/w/.kaji/uploads/notes.txt":               "notes.txt",
	} {
		if got := PromptFileName(at); got != want {
			t.Errorf("%q = %q, want %q", at, got, want)
		}
	}
}

func TestPromptUseSummary(t *testing.T) {
	p := SavedPrompt{Fields: []PromptField{{Name: "who"}, {Name: "fast", Label: "In a hurry", Type: PromptFieldBool}, {Name: "slow", Type: PromptFieldBool}, {Name: "shots", Type: PromptFieldImage}, {Name: "empty"}}}
	use := PromptUse{Fields: map[string]string{"who": " Ada\nand Bob ", "fast": "true", "slow": "false", "shots": ".kaji/uploads/12345678-a.png\nb.png", "gone": "x"}, Selection: "text"}
	if got, want := use.Summary(p), "Ada and Bob · In a hurry · a.png · b.png"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if got := (PromptUse{Selection: "some\ntext"}).Summary(p); got != "some text" {
		t.Errorf("summary of a selection = %q", got)
	}
}
