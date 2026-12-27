package remotedesktop

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	editor = App{PID: 1, Name: "Editor", BundleID: "org.example.editor"}
	mail   = App{PID: 2, Name: "Mail", BundleID: "com.apple.mail"}
	kaji   = App{PID: 3, Name: "Kaji", BundleID: "dev.yldm.kaji"}
)

// appScreen is a computer with an editor on the left half of its screen and a mail app on the right one.
type appScreen struct {
	*fakeBackend
	front App
}

func (s *appScreen) Apps() []App           { return []App{editor, mail} }
func (s *appScreen) FrontApp() (App, bool) { return s.front, s.front.PID != 0 }
func (s *appScreen) AppAt(x, y int) (App, bool) {
	switch {
	case y > 900:
		return App{}, false
	case x < 800:
		return editor, true
	}
	return mail, true
}
func (s *appScreen) Activate(app App) { s.front = app }
func (s *appScreen) Controls(App, bool, func(*Control) bool, int, time.Time) ([]Control, bool, error) {
	return []Control{{Role: "button", Name: "Save", Ref: noControl{}}}, false, nil
}

type noControl struct{}

func (noControl) Do(string) error      { return nil }
func (noControl) SetText(string) error { return nil }
func (noControl) Release()             {}

func TestSessionsAskForApps(t *testing.T) {
	screen := &appScreen{fakeBackend: newFake(3200, 2000), front: editor}
	asks, allowed := true, map[string]bool{}
	s := New(Options{Backend: screen, SessionsEnabled: func() bool { return true }, AsksForApps: func() bool { return asks }, AppAllowed: func(a Controller, app App) bool { return allowed[a.ID+" "+app.ID()] }})
	a := Controller{ID: "ag1"}
	needs := func(what string, err error, app App) {
		t.Helper()
		var need *AppNotAllowedError
		if !errors.As(err, &need) || need.App != app {
			t.Fatalf("%s: %v, want a question for %s", what, err, app.Name)
		}
		if got := screen.callsSnapshot(); len(got) != 0 {
			t.Fatalf("%s reached the computer: %q", what, got)
		}
	}
	at := func(kind string, x float64) protocol.RemoteDesktopInput {
		return protocol.RemoteDesktopInput{Kind: kind, X: x, Y: 100}
	}
	key := protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: "enter"}

	needs("a click", s.SessionInput(a, 0, at(protocol.RemoteInputClick, 1000)), mail)
	needs("a key", s.SessionInput(a, 0, key), editor)
	_, err := s.SessionControls(a, "mail", "", false)
	needs("the controls", err, mail)

	// A drag that ends in an app that is not allowed does not even start.
	allowed["ag1 "+editor.ID()] = true
	drag := []protocol.RemoteDesktopInput{at(protocol.RemoteInputDown, 100), at(protocol.RemoteInputMove, 1000), at(protocol.RemoteInputUp, 1000)}
	needs("a drag", s.SessionInput(a, 0, drag...), mail)
	needs("another session", s.SessionInput(Controller{ID: "ag2"}, 0, key), editor)

	if err := s.SessionInput(a, 0, key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionControls(a, "editor", "", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SessionControlDo(a, 1, "press"); err != nil {
		t.Fatal(err)
	}
	// Taken back, it also counts for the controls read before.
	clear(allowed)
	var need *AppNotAllowedError
	if err := s.SessionControlDo(a, 1, "press"); !errors.As(err, &need) {
		t.Fatalf("pressed a control of an app taken back: %v", err)
	}

	// A session must not answer its own question.
	screen.front = kaji
	allowed["ag1 "+kaji.ID()] = true
	if err := s.SessionInput(a, 0, key); err == nil || !strings.Contains(err.Error(), "off limits") {
		t.Fatalf("a key for Kaji: %v", err)
	}
	s.BringForward(editor)
	if screen.front != editor {
		t.Fatalf("%s is in front", screen.front.Name)
	}
	if err := s.SessionInput(a, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 10, Y: 799}); !errors.Is(err, errNoAppThere) {
		t.Fatalf("a click on what no app owns: %v", err)
	}

	asks = false
	if err := s.SessionInput(a, 0, drag...); err != nil {
		t.Fatal(err)
	}
	if got := screen.callsSnapshot(); !slices.Contains(got, "key enter") || len(got) < 5 {
		t.Fatalf("calls %q", got)
	}
}

func TestAppsUnknownWhereSessionsAskForThem(t *testing.T) {
	s := New(Options{Backend: newFake(3200, 2000), SessionsEnabled: func() bool { return true }, AsksForApps: func() bool { return true }, AppAllowed: func(Controller, App) bool { return true }})
	if err := s.SessionInput(Controller{ID: "ag1"}, 0, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: "a"}); !errors.Is(err, errAppsUnknown) {
		t.Fatalf("a key where apps cannot be told apart: %v", err)
	}
	if s.Status().KnowsApps {
		t.Fatal("the status says that it knows them")
	}
}
