//go:build !js

package prwatch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func watching(w *Watches) (ids []string) {
	for _, s := range w.List("") {
		ids = append(ids, s.SessionID)
	}
	slices.Sort(ids)
	return ids
}

// Watches that cannot be read when the daemon starts are neither lost nor written over by the next one.
func TestWatchesThatCannotBeReadAreKept(t *testing.T) {
	home := t.TempDir()
	forge := &fakeForge{snap: openSnapshot()}
	active := map[string]bool{"a": true, "b": true}
	w, _ := newTestWatches(t, home, forge, &inbox{}, active)
	if _, err := w.Subscribe(t.Context(), "a", prURL); err != nil {
		t.Fatal(err)
	}
	w.Close()

	// A folder in the place of the file fails to be read whoever runs the test.
	file := filepath.Join(home, "change-request-watches.json")
	away := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	away(file, file+".away")
	if err := os.Mkdir(file, 0o755); err != nil {
		t.Fatal(err)
	}
	next, _ := newTestWatches(t, home, forge, &inbox{}, active)
	if err := next.Start(); err == nil {
		t.Fatal("the start hides that the watches cannot be read")
	}
	if _, err := next.Unsubscribe("a", prURL); err == nil {
		t.Error("a watch that nobody could read passed for removed")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	away(file+".away", file)
	if _, err := next.Subscribe(t.Context(), "b", prURL); err != nil {
		t.Fatal(err)
	}
	if got := watching(next); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("watching: %v", got)
	}
	next.Close()
	after, _ := newTestWatches(t, home, forge, &inbox{}, active)
	if err := after.Start(); err != nil {
		t.Fatal(err)
	}
	if got := watching(after); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("after a restart: %v", got)
	}
}

// One watch that does not parse takes no other one with it.
func TestAWatchThatDoesNotParse(t *testing.T) {
	home := t.TempDir()
	forge := &fakeForge{snap: openSnapshot()}
	active := map[string]bool{"a": true}
	w, _ := newTestWatches(t, home, forge, &inbox{}, active)
	if _, err := w.Subscribe(t.Context(), "a", prURL); err != nil {
		t.Fatal(err)
	}
	w.Close()
	file := filepath.Join(home, "change-request-watches.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(data), "[", `[{"url": 7},`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	next, _ := newTestWatches(t, home, forge, &inbox{}, active)
	if err := next.Start(); err != nil {
		t.Error(err)
	}
	if got := watching(next); !slices.Equal(got, []string{"a"}) {
		t.Errorf("watching: %v", got)
	}
}
