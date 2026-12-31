//go:build darwin && !ios

package remotedesktop

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func fakeCLI(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAGrantThatOnlyANewProcessSeesCounts(t *testing.T) {
	granted := fakeCLI(t, `[ "$1" = `+ScreenGrantUse+` ] && echo `+protocol.RemoteDesktopPermGranted)
	if screen, _ := NewBackend(granted).Permissions(); screen != protocol.RemoteDesktopPermGranted {
		t.Fatalf("screen = %q although a new process may record it", screen)
	}
	want := ScreenPermission()
	for name, script := range map[string]string{"refused": "echo " + protocol.RemoteDesktopPermDenied, "older CLI": "echo unknown command >&2; exit 1"} {
		if screen, _ := NewBackend(fakeCLI(t, script)).Permissions(); screen != want {
			t.Errorf("%s: screen = %q, want this process's own %q", name, screen, want)
		}
	}
}

func TestAClickOnMacOSCarriesItsCount(t *testing.T) {
	realAll, realOne := multiClick, countedClick
	t.Cleanup(func() { multiClick, countedClick = realAll, realOne })
	var button string
	var count int
	multiClick = func(b string, n int) error {
		button, count = b, n
		return nil
	}
	for _, clicks := range []int{1, 2, 3} {
		if err := (&macBackend{}).Click(protocol.RemoteButtonRight, 1, clicks); err != nil {
			t.Fatal(err)
		}
		if button != "right" || count != clicks {
			t.Errorf("%d clicks: %d of %q, want %d of right", clicks, count, button, clicks)
		}
	}

	var made []int
	countedClick = func(_ string, n int) error {
		made = append(made, n)
		return nil
	}
	count = 0
	if err := (&macBackend{}).Click(protocol.RemoteButtonLeft, 2, 2); err != nil || count != 0 || !slices.Equal(made, []int{2}) {
		t.Errorf("the second click of a double click: %v, clicks %v after %d others, want only the second", err, made, count)
	}
}

func TestTheSecondPressOnMacOSCarriesItsCount(t *testing.T) {
	real := countedButton
	t.Cleanup(func() { countedButton = real })
	var made []string
	countedButton = func(b string, down bool, n int) error {
		made = append(made, fmt.Sprintf("%s %v %d", b, down, n))
		return nil
	}
	for _, down := range []bool{true, false} {
		if err := (&macBackend{}).Button(protocol.RemoteButtonLeft, down, 2); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"left true 2", "left false 2"}; !slices.Equal(made, want) {
		t.Fatalf("events %q, want %q", made, want)
	}
}

// TestAClickEventCarriesItsCount makes an event without posting it.
func TestAClickEventCarriesItsCount(t *testing.T) {
	ev := newClickEvent(cgEventLeftMouseDown, cgPoint{X: 1, Y: 1}, 0, 2)
	if ev == 0 {
		t.Skip("CoreGraphics makes no events here")
	}
	defer cg.release(ev)
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatal(err)
	}
	var integer func(event uintptr, field uint32) int64
	purego.RegisterLibFunc(&integer, lib, "CGEventGetIntegerValueField")
	if n := integer(ev, cgMouseEventClickState); n != 2 {
		t.Fatalf("click state %d, want 2", n)
	}
}
