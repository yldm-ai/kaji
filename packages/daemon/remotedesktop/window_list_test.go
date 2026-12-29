package remotedesktop

import (
	"errors"
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// windowScreen is a computer with open windows.
type windowScreen struct {
	*fakeBackend
	windows []Window
}

func (s *windowScreen) Windows() ([]Window, error) { return s.windows, nil }

func (s *windowScreen) ShowWindow(id string) error {
	if !slices.ContainsFunc(s.windows, func(w Window) bool { return w.ID == id }) {
		return ErrWindowGone
	}
	return s.record("show " + id)
}

func TestWindows(t *testing.T) {
	screen := &windowScreen{fakeBackend: newFake(1600, 1000), windows: []Window{
		{ID: "a", App: "Editor", Title: " main.go\n  \x00\xff" + strings.Repeat("長", 300), Bounds: image.Rect(10, 10, 500, 400), Front: true},
		{ID: "b", App: "Mail", Title: "Inbox", Bounds: image.Rect(990, 0, 1090, 80)},
		{ID: "c", App: "Notes", Title: "Away", Bounds: image.Rect(-5000, 0, -4000, 80), Minimized: true},
		{ID: "d", App: "Music"},
	}}
	on := false
	s := New(Options{Backend: screen, Enabled: func() bool { return on }})
	if !s.CanListWindows() || New(Options{Backend: newFake(10, 10)}).CanListWindows() {
		t.Fatal("does not tell which computers know their windows")
	}
	if _, err := s.Windows(); !errors.Is(err, ErrDisabled) {
		t.Fatalf("lists with remote desktop off: %v", err)
	}
	if err := s.ShowWindow("a"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("shows with remote desktop off: %v", err)
	}
	on = true
	list, err := s.Windows()
	if err != nil || len(list) != 4 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if title := []rune(list[0].Title); !strings.HasPrefix(list[0].Title, "main.go ") || len(title) != maxWindowTitle+1 || title[maxWindowTitle] != '…' {
		t.Fatalf("title = %q", list[0].Title)
	}
	on0, on1 := list[0].DisplayID, list[1].DisplayID
	if on0 == nil || *on0 != 0 || on1 == nil || *on1 != 1 || list[2].DisplayID != nil || list[3].DisplayID != nil {
		t.Fatalf("displays of %+v", list)
	}
	if !list[0].Front || list[1].Front || !list[2].Minimized {
		t.Fatalf("list = %+v", list)
	}
	if err := s.ShowWindow("c"); err != nil || !slices.Equal(screen.callsSnapshot(), []string{"show c"}) {
		t.Fatalf("show = %v, %q", err, screen.callsSnapshot())
	}
	if err := s.ShowWindow("z"); !errors.Is(err, ErrWindowGone) {
		t.Fatalf("a closed window: %v", err)
	}
}

func TestWindowsNeedTheGrants(t *testing.T) {
	for _, denied := range []func(*fakeBackend){
		func(f *fakeBackend) { f.screenOK = protocol.RemoteDesktopPermDenied },
		func(f *fakeBackend) { f.inputOK = protocol.RemoteDesktopPermDenied },
	} {
		screen := &windowScreen{fakeBackend: newFake(100, 100), windows: []Window{{ID: "a", App: "Editor"}}}
		denied(screen.fakeBackend)
		s := New(Options{Backend: screen, Enabled: func() bool { return true }})
		if _, err := s.Windows(); err == nil {
			t.Fatal("lists the windows without a grant")
		}
		if err := s.ShowWindow("a"); err == nil || len(screen.callsSnapshot()) != 0 {
			t.Fatalf("shows a window without a grant: %v", err)
		}
	}
}
