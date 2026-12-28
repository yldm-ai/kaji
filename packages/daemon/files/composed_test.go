//go:build !js

package files

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/text/unicode/norm"
)

// macOS apps save files under names whose accents and voicing marks are characters of their own, which is not how people type them.
func TestNamesWithMarksApart(t *testing.T) {
	root := commitFiles(t, "main.go", ".gitignore")
	runGit(t, root, "config", "core.precomposeunicode", "true")
	saved, hidden := norm.NFD.String("がんばる.md"), norm.NFD.String("ごみ.log")
	for name, text := range map[string]string{saved: "notes", hidden: "noise", ".gitignore": "*.log\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewService()
	found := func(query string) []string {
		t.Helper()
		entries, err := svc.Search(root, query, 10)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Collect(func(yield func(string) bool) {
			for _, e := range entries {
				if !yield(norm.NFC.String(e.Name)) {
					return
				}
			}
		})
	}
	for _, query := range []string{"がん", norm.NFD.String("がん")} {
		if got := found(query); !slices.Equal(got, []string{"がんばる.md"}) {
			t.Errorf("a search for %+q finds %q", query, got)
		}
	}
	entries, err := svc.List(root, "")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(entries, func(e protocol.FileEntry) bool { return e.Name == saved })
	if i < 0 || entries[i].GitState != "?" {
		t.Errorf("a new file is not marked: %+v", entries)
	}
	if ignored, err := GitIgnoredPaths(root); err != nil || !IsIgnored(ignored, hidden) {
		t.Fatalf("ignored = %v, %v", ignored, err)
	}
	if got := found("log"); len(got) != 0 {
		t.Errorf("a search finds the ignored %q", got)
	}
}
