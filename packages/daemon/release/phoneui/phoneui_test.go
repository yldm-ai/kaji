//go:build !js && !ios && !android

package phoneui

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func webBuild(t *testing.T, app string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"index.html":          "<html><head></head><body></body></html>",
		"nsgo.json":           `{"version":"1.2.3","wasm":"app.wasm"}`,
		"app.wasm":            "plain " + app,
		"app.wasm.br":         "br " + app,
		"app.wasm.gz":         "gz " + app,
		"app.wasm.gzip":       "gz " + app,
		"sounds/bell.wav":     "ring",
		"sounds/bell.wav.txt": "notes",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func sum(t *testing.T, ui protocol.PhoneUI, path string) string {
	t.Helper()
	for _, f := range ui.Files {
		if f.Path == path {
			return f.SHA256
		}
	}
	return ""
}

func TestPublishedInterfaceIsRead(t *testing.T) {
	s := New(t.TempDir())
	if ui, err := s.Current(); err != nil || ui.Revision != "" {
		t.Fatalf("before anything is published: %+v, %v", ui, err)
	}
	first, err := s.Publish(webBuild(t, "one"))
	if err != nil {
		t.Fatal(err)
	}
	if first.Version != "1.2.3" || first.Contract != protocol.PhoneUIContract || len(first.Files) != 5 {
		t.Errorf("published %+v", first)
	}
	for _, left := range []string{"app.wasm", "app.wasm.br", "app.wasm.gz"} {
		if sum(t, first, left) != "" {
			t.Errorf("phones would download %s too", left)
		}
	}
	page, err := s.ReadChunk(sum(t, first, "index.html"), 0)
	if err != nil || !strings.Contains(string(page), "same-origin") {
		t.Errorf("the page %q does not connect to where it came from (%v)", page, err)
	}
	if rest, err := s.ReadChunk(sum(t, first, "app.wasm.gzip"), 3); err != nil || string(rest) != "one" {
		t.Errorf("from the middle: %q, %v", rest, err)
	}

	again, err := s.Publish(webBuild(t, "one"))
	if err != nil || again.Revision != first.Revision {
		t.Errorf("the same build has the revisions %s and %s (%v)", first.Revision, again.Revision, err)
	}
	second, err := s.Publish(webBuild(t, "two"))
	if err != nil || second.Revision == first.Revision {
		t.Fatalf("another build has the revision %s (%v)", second.Revision, err)
	}
	old := sum(t, first, "app.wasm.gzip")
	if _, err := s.ReadChunk(old, 0); err != nil {
		t.Errorf("a phone in the middle of its download: %v", err)
	}
	if _, err := s.Publish(webBuild(t, "three")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadChunk(old, 0); !errors.Is(err, ErrGone) {
		t.Errorf("two builds later: %v", err)
	}
	if _, err := os.Stat(s.file(old)); !os.IsNotExist(err) {
		t.Errorf("the file of an old build stays: %v", err)
	}
	if _, err := s.ReadChunk("../published.json", 0); !errors.Is(err, ErrGone) {
		t.Errorf("a path in place of a hash: %v", err)
	}
	if err := s.Withdraw(); err != nil {
		t.Fatal(err)
	}
	if ui, err := s.Current(); err != nil || ui.Revision != "" {
		t.Errorf("after it was withdrawn: %+v, %v", ui, err)
	}
}

func TestOnlyWebBuildsArePublished(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.Publish(t.TempDir()); err == nil {
		t.Error("an empty folder was published")
	}
	dir := webBuild(t, "one")
	if err := os.Remove(filepath.Join(dir, "app.wasm.gzip")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(dir); err == nil {
		t.Error("a build without the compressed app was published")
	}
}

func TestWatchHearsOfAnotherProcess(t *testing.T) {
	home := t.TempDir()
	heard := make(chan protocol.PhoneUI, 4)
	if err := New(home).Watch(t.Context(), slog.New(slog.DiscardHandler), func(ui protocol.PhoneUI) { heard <- ui }); err != nil {
		t.Fatal(err)
	}
	next := func() protocol.PhoneUI {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		select {
		case ui := <-heard:
			return ui
		case <-ctx.Done():
			t.Fatal("heard nothing")
			return protocol.PhoneUI{}
		}
	}
	other := New(home)
	want, err := other.Publish(webBuild(t, "one"))
	if err != nil {
		t.Fatal(err)
	}
	if got := next(); got.Revision != want.Revision {
		t.Errorf("heard of %q, want %q", got.Revision, want.Revision)
	}
	if err := other.Withdraw(); err != nil {
		t.Fatal(err)
	}
	if got := next(); got.Revision != "" {
		t.Errorf("heard of %q after it was withdrawn", got.Revision)
	}
}

func TestTheComputerSaysWhatItsPhonesShow(t *testing.T) {
	s := New(t.TempDir())
	if err := s.SetPhones(protocol.PhoneUIOn); err != nil {
		t.Fatal(err)
	}
	if ui, err := s.Current(); err != nil || ui.On {
		t.Errorf("with nothing published phones are told %+v, %v", ui, err)
	}
	changes := make(chan protocol.PhoneUI, 8)
	if err := s.Watch(t.Context(), slog.Default(), func(ui protocol.PhoneUI) { changes <- ui }); err != nil {
		t.Fatal(err)
	}
	next := func() protocol.PhoneUI {
		t.Helper()
		select {
		case ui := <-changes:
			return ui
		case <-time.After(10 * time.Second):
			t.Fatal("phones were not told")
			return protocol.PhoneUI{}
		}
	}
	first, err := s.Publish(webBuild(t, "one"))
	if err != nil {
		t.Fatal(err)
	}
	if ui := next(); !ui.On || ui.Revision != first.Revision {
		t.Errorf("after it was published: %+v", ui)
	}
	if err := s.SetPhones(protocol.PhoneUIOff); err != nil {
		t.Fatal(err)
	}
	if ui := next(); ui.On || ui.Revision != "" {
		t.Errorf("while it is off: %+v", ui)
	}
	// What is published meanwhile waits.
	second, err := s.Publish(webBuild(t, "two"))
	if err != nil {
		t.Fatal(err)
	}
	if ui, err := s.Current(); err != nil || ui.Revision != "" {
		t.Errorf("published while it is off: %+v, %v", ui, err)
	}
	if err := s.SetPhones(protocol.PhoneUIOn); err != nil {
		t.Fatal(err)
	}
	if ui := next(); !ui.On || ui.Revision != second.Revision {
		t.Errorf("on again: %+v", ui)
	}
}
