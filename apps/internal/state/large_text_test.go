//go:build (darwin && !ios) || (linux && !android)

package state

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestLargeTextShowsWhenAskedFor opens a log over the size for editing, shows it, and lets it grow.
func TestLargeTextShowsWhenAskedFor(t *testing.T) {
	app, s, work := startTrashApp(t)
	log := strings.Repeat("2026-12-27 08:00:00 order 12 is late\n", 70_000)
	putFile(t, work, "server.log", log)
	putFile(t, work, "huge.log", strings.Repeat("x", protocol.MaxFileDownloadBytes+1))
	tab := func() OpenFileTab {
		app.Settle()
		t, _ := s.ActiveOpenFileTab()
		return t
	}

	s.OpenFile("server.log")
	app.WaitUntil(10*time.Second, func() bool { return tab().SubscriptionID != "" })
	if got := tab(); !got.LargeText() || got.Whole || got.Content != "" || got.Size != int64(len(log)) {
		t.Fatalf("opened as large %v, whole %v with %d of %d bytes", got.LargeText(), got.Whole, len(got.Content), got.Size)
	}
	shown := 0
	s.ShowLargeText("server.log", func() { shown++ })
	app.WaitUntil(20*time.Second, func() bool { return shown == 1 })
	if got := tab(); !got.Whole || got.Content != log || got.Dirty() {
		t.Fatalf("shows whole %v with %d bytes, unsaved %v", got.Whole, len(got.Content), got.Dirty())
	}

	// The client of the test passes no events on.
	changes := func(text string) {
		t.Helper()
		putFile(t, work, "server.log", text)
		v, err := s.Client().FileVersion(t.Context(), work, "server.log")
		if err != nil {
			t.Fatal(err)
		}
		s.applyFileVersion("server.log", v)
		if got := tab(); got.DiskState != DiskChanged {
			t.Fatalf("the tab says %q about the file on disk", got.DiskState)
		}
	}
	changes(log + "one more\n")
	if got := tab(); got.Content != log {
		t.Fatalf("loaded %d bytes without being asked", len(got.Content))
	}
	s.ReloadOpenFile("server.log")
	app.WaitUntil(20*time.Second, func() bool { return tab().Content == log+"one more\n" })
	if got := tab(); !got.Whole || got.DiskState != "" || got.SubscriptionID == "" {
		t.Fatalf("after the reload: whole %v, %q, watched as %q", got.Whole, got.DiskState, got.SubscriptionID)
	}
	changes("short\n")
	s.ReloadOpenFile("server.log")
	app.WaitUntil(20*time.Second, func() bool { return tab().Content == "short\n" })
	if got := tab(); got.Whole || got.Binary {
		t.Fatalf("a short text is still large: %+v", got)
	}

	s.OpenFile("huge.log")
	app.WaitUntil(10*time.Second, func() bool { return tab().Path == "huge.log" })
	s.ShowLargeText("huge.log", func() { shown++ })
	app.WaitUntil(10*time.Second, func() bool { return shown == 2 })
	if got := tab(); got.Whole || got.Content != "" {
		t.Fatalf("%d bytes were loaded", len(got.Content))
	}
}

// TestAnEmptyFileOpensToWriteIn opens files whose kind has a preview: a new one has nothing in it yet.
func TestAnEmptyFileOpensToWriteIn(t *testing.T) {
	app, s, work := startTrashApp(t)
	putFile(t, work, "new.md", "")
	putFile(t, work, "read me.md", "# Read me\n")
	putFile(t, work, "new.csv", "")
	for name, want := range map[string]string{"new.md": FileViewerSource, "read me.md": FileViewerPreview, "new.csv": FileViewerPreview} {
		s.OpenFile(name)
		app.WaitUntil(10*time.Second, func() bool {
			app.Settle()
			tab, ok := s.ActiveOpenFileTab()
			return ok && tab.Path == name && tab.SubscriptionID != ""
		})
		if got := s.FileViewer(name, ""); got != want {
			t.Errorf("%s opens in %q, want %q", name, got, want)
		}
	}
}
