//go:build darwin && !ios

package uiserver

import (
	"math"
	"os"
	"reflect"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/yldm-ai/kaji/packages/client/uilink"
)

// AppKit takes windows only on the main thread, on which init runs.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		panic(err)
	}
	if _, err := objc.RegisterClass("KajiTreeTestControl", objc.GetClass("NSView"), nil, nil, []objc.MethodDef{
		{Cmd: sel("accessibilityPerformPress"), Fn: func(objc.ID, objc.SEL) bool { return true }},
	}); err != nil {
		panic(err)
	}
	app := objc.ID(objc.GetClass("NSApplication")).Send(sel("sharedApplication"))
	go func() { os.Exit(m.Run()) }()
	app.Send(sel("run"))
}

// testWindow makes a window that is never shown, with a button in a group and a password field, and returns its number.
func testWindow(t *testing.T) int {
	t.Helper()
	made := make(chan int)
	var window objc.ID
	onMain(func() {
		window = objc.ID(objc.GetClass("NSWindow")).Send(sel("alloc")).Send(sel("initWithContentRect:styleMask:backing:defer:"), rect{100, 100, 400, 300}, uint(1), uint(2), false)
		window.Send(sel("setReleasedWhenClosed:"), false)
		window.Send(sel("setTitle:"), nsString("Test window"))
		view := func(class string, frame rect) objc.ID {
			return objc.ID(objc.GetClass(class)).Send(sel("alloc")).Send(sel("initWithFrame:"), frame)
		}
		group := view("NSView", rect{10, 20, 300, 200})
		button := view("NSButton", rect{30, 40, 100, 30})
		button.Send(sel("setTitle:"), nsString("Press"))
		button.Send(sel("setAccessibilityIdentifier:"), nsString("press"))
		button.Send(sel("setEnabled:"), false)
		group.Send(sel("addSubview:"), button)
		for i, class := range []string{"NSTextField", "NSSecureTextField"} {
			field := view(class, rect{30, 90 + 40*float64(i), 100, 24})
			field.Send(sel("setStringValue:"), nsString("words"))
			group.Send(sel("addSubview:"), field)
		}
		// NSGo's controls describe themselves by the methods of NSAccessibility alone.
		custom := view("KajiTreeTestControl", rect{150, 40, 50, 30})
		custom.Send(sel("setAccessibilityElement:"), true)
		custom.Send(sel("setAccessibilityRole:"), nsString("AXCheckBox"))
		custom.Send(sel("setAccessibilityLabel:"), nsString("Agree"))
		custom.Send(sel("setAccessibilityIdentifier:"), nsString("agree"))
		custom.Send(sel("setAccessibilityEnabled:"), true)
		group.Send(sel("addSubview:"), custom)
		window.Send(sel("contentView")).Send(sel("addSubview:"), group)
		made <- objc.Send[int](window, sel("windowNumber"))
	})
	t.Cleanup(func() { onMain(func() { window.Send(sel("release")) }) })
	return <-made
}

func windowTree(t *testing.T, number int, values bool) ([]uilink.Element, error) {
	t.Helper()
	type tree struct {
		all []uilink.Element
		err error
	}
	got := make(chan tree)
	onMain(func() {
		all, err := readTree(number, values)
		got <- tree{all, err}
	})
	v := <-got
	return v.all, v.err
}

func TestTheAppListsItsOwnControls(t *testing.T) {
	number := testWindow(t)
	if _, err := windowTree(t, number+1000000, false); err != errNoWindow {
		t.Errorf("an unknown window gives %v", err)
	}
	all, err := windowTree(t, number, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 || all[0].Path != "0" || all[0].Role != "AXWindow" || all[0].Name != "Test window" || all[0].Bounds.X != 0 || all[0].Bounds.Y != 0 || all[0].Bounds.Width != 400 || all[0].Disabled {
		t.Fatalf("tree = %+v", all)
	}
	var button, custom uilink.Element
	fields := map[string]bool{}
	for _, v := range all {
		switch v.Role {
		case "AXButton":
			if v.ID == "press" {
				button = v
			}
		case "AXCheckBox":
			custom = v
		case "AXTextField":
			fields[v.Value] = true
		}
	}
	// The group and the content view only hold others, so the button is right below the window.
	if button.Name != "Press" || !button.Disabled || len(button.Path) != len("0.0") {
		t.Errorf("button = %+v", button)
	}
	// 40 points up from the group's bottom, which is 20 above that of the window.
	if custom.Name != "Agree" || custom.ID != "agree" || custom.Disabled || !reflect.DeepEqual(custom.Actions, []string{"AXPress"}) {
		t.Errorf("control with the methods alone = %+v", custom)
	}
	// AppKit reports a point more on each side of it.
	want := uilink.Bounds{X: 40, Y: all[0].Bounds.Height - 20 - 40 - 30, Width: 100, Height: 30}
	near := func(a, b float64) bool { return math.Abs(a-b) <= 3 }
	if b := button.Bounds; !near(b.X, want.X) || !near(b.Y, want.Y) || !near(b.Width, want.Width) || !near(b.Height, want.Height) {
		t.Errorf("button is at %+v, want about %+v", b, want)
	}
	if !reflect.DeepEqual(fields, map[string]bool{"words": true, "": true}) {
		t.Errorf("values = %v, want the text and nothing of the password", fields)
	}
	all, err = windowTree(t, number, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range all {
		if v.Value != "" {
			t.Errorf("value without --values: %+v", v)
		}
	}
}
