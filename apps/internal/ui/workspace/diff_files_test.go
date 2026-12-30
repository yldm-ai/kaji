//go:build !js

package workspace

import "testing"

func TestDiffLanguageForPathIgnoresTheCase(t *testing.T) {
	if got := DiffLanguageForPath("dir/MAIN.GO"); got != "go" {
		t.Fatalf("got %q, want go", got)
	}
	if got := DiffLanguageForPath("dir/App.TSX"); got != "tsx" {
		t.Fatalf("got %q, want tsx", got)
	}
	if got := DiffLanguageForPath("dir/README.MARKDOWN"); got != "markdown" {
		t.Fatalf("got %q, want markdown", got)
	}
	if got := DiffLanguageForPath("dir/file.UNKNOWNEXT"); got != "dir/file.UNKNOWNEXT" {
		t.Fatalf("got %q", got)
	}
}
