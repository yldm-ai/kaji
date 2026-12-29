//go:build darwin && !ios

package remotedesktop

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestControlWords(t *testing.T) {
	for name, words := range map[string]string{"AXPopUpButton": "pop up button", "AXPress": "press", "AXShowMenu": "show menu"} {
		if got := roleWords(name); got != words {
			t.Errorf("roleWords(%q) = %q", name, got)
		}
		if got := actionName(words); got != name {
			t.Errorf("actionName(%q) = %q", words, got)
		}
	}
	if got := cutText(" one\n two\t"); got != "one two" {
		t.Errorf("cutText = %q", got)
	}
}

// The strings and arrays of the system must read back; no other app takes part.
func TestControlsLoad(t *testing.T) {
	if !loadControls() {
		t.Fatal("the Accessibility API did not load")
	}
	pooled(func() {
		if n := axc.count(axc.names); n != len(controlAttrs) {
			t.Fatalf("%d attribute names", n)
		}
		if got := cfText(axc.index(axc.names, atChildren)); got != "AXChildren" {
			t.Fatalf("the last name is %q", got)
		}
		if cfText(axc.yes) != "1" || !ax.truth(axc.yes) {
			t.Fatal("the constant for true is not true")
		}
	})
}

// It only reads, and only where the system already lets this program use the Accessibility API. The Finder runs on every desktop and always has menus, whatever is in front.
func TestControlsOfTheFinder(t *testing.T) {
	b := &macBackend{}
	if _, input := b.Permissions(); input != protocol.RemoteDesktopPermGranted {
		t.Skip("this program may not read other apps here")
	}
	out, err := exec.CommandContext(t.Context(), "/usr/bin/pgrep", "-x", "-u", strconv.Itoa(os.Getuid()), "Finder").Output()
	pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid == 0 {
		t.Skip("no Finder runs here")
	}
	found, _, err := b.Controls(App{PID: pid, Name: "Finder"}, true, func(*Control) bool { return true }, 50, time.Now().Add(controlsReadTime))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range found {
		c.Ref.Release()
	}
	if len(found) == 0 || found[0].Role != "menu bar item" {
		t.Fatalf("the menu bar has %d controls", len(found))
	}
}

// It only reads, and only where the system already lets this program use the Accessibility API.
func TestAppInFrontAndUnderAPoint(t *testing.T) {
	b := &macBackend{}
	if _, input := b.Permissions(); input != protocol.RemoteDesktopPermGranted {
		t.Skip("this program may not read other apps here")
	}
	if front, ok := b.FrontApp(); !ok || front.PID == 0 {
		t.Skip("no app is in front")
	}
	app, ok := b.AppAt(60, 5)
	if !ok || app.ID() == "" {
		t.Fatalf("no app at the left end of the menu bar: %+v", app)
	}
}
