//go:build darwin && !ios

package remotedesktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/go-vgo/robotgo/darwin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewBackend returns macOS's backend: robotgo's pure-Go CoreGraphics bindings for capture and input, and the two CoreGraphics calls they lack (the Screen Recording grant and drag events) through purego, so the daemon still builds without cgo. kajiCLI is the kaji executable a new process of which is asked for the Screen Recording grant; empty is none.
func NewBackend(kajiCLI string) Backend {
	b := &macBackend{}
	if kajiCLI != "" {
		b.newProcess.ask = func() bool { return askScreenGrant(kajiCLI) }
	}
	return b
}

type macBackend struct{ newProcess screenGrant }

// openSettingsTimeout bounds opening System Settings, which returns before its window shows.
const openSettingsTimeout = 10 * time.Second

type cgPoint struct{ X, Y float64 }

var cg struct {
	once        sync.Once
	ok          bool
	preflight   func() bool
	request     func() bool
	createMouse func(source uintptr, typ uint32, p cgPoint, button uint32) uintptr
	setInteger  func(event uintptr, field uint32, value int64)
	post        func(tap uint32, event uintptr)
	release     func(cf uintptr)
}

func loadCG() bool {
	cg.once.Do(func() {
		lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&cg.preflight, lib, "CGPreflightScreenCaptureAccess")
		purego.RegisterLibFunc(&cg.request, lib, "CGRequestScreenCaptureAccess")
		purego.RegisterLibFunc(&cg.createMouse, lib, "CGEventCreateMouseEvent")
		purego.RegisterLibFunc(&cg.setInteger, lib, "CGEventSetIntegerValueField")
		purego.RegisterLibFunc(&cg.post, lib, "CGEventPost")
		purego.RegisterLibFunc(&cg.release, cf, "CFRelease")
		cg.ok = true
	})
	return cg.ok
}

func (*macBackend) Supported() (bool, string) {
	if !loadCG() {
		return false, "CoreGraphics is unavailable"
	}
	return true, ""
}

func (*macBackend) Displays() []protocol.RemoteDisplay {
	n := darwin.DisplaysNum()
	out := make([]protocol.RemoteDisplay, 0, n)
	for i := range n {
		r := darwin.GetScreenRect(i)
		out = append(out, protocol.RemoteDisplay{ID: i, X: r.X, Y: r.Y, Width: r.W, Height: r.H, Scale: darwin.ScaleF(i), Primary: r.X == 0 && r.Y == 0})
	}
	return out
}

func (b *macBackend) Capture(d protocol.RemoteDisplay) (*image.RGBA, error) {
	if ScreenPermission() == protocol.RemoteDesktopPermDenied && b.newProcess.Granted() {
		return captureInNewProcess(d)
	}
	// The rectangle is the display's own, in points from its corner.
	return darwin.Capture(0, 0, d.Width, d.Height, d.ID)
}

func (*macBackend) Cursor() (int, int) { return darwin.Location() }

// captureInNewProcess takes the picture with macOS's own tool, for a daemon that may record the screen but was refused before: its own captures stay without the windows until it starts anew.
func captureInNewProcess(d protocol.RemoteDisplay) (*image.RGBA, error) {
	dir, err := os.MkdirTemp("", "kaji-screen-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "screen.png")
	ctx, cancel := context.WithTimeout(context.Background(), screenGrantTimeout)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-t", "png", fmt.Sprintf("-R%d,%d,%d,%d", d.X, d.Y, d.Width, d.Height), path).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("take a picture of the screen: %w: %s", err, bytes.TrimSpace(out))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("take a picture of the screen: %w", err)
	}
	defer f.Close()
	pic, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("take a picture of the screen: %w", err)
	}
	if rgba, ok := pic.(*image.RGBA); ok {
		return rgba, nil
	}
	rgba := image.NewRGBA(image.Rect(0, 0, pic.Bounds().Dx(), pic.Bounds().Dy()))
	draw.Draw(rgba, rgba.Bounds(), pic, pic.Bounds().Min, draw.Src)
	return rgba, nil
}

// ScreenPermission is what macOS says to this process about recording the screen, a protocol.RemoteDesktopPerm value.
func ScreenPermission() string {
	if loadCG() && cg.preflight() {
		return protocol.RemoteDesktopPermGranted
	}
	return protocol.RemoteDesktopPermDenied
}

func (b *macBackend) Permissions() (string, string) {
	screen, input := ScreenPermission(), protocol.RemoteDesktopPermDenied
	if screen == protocol.RemoteDesktopPermDenied && b.newProcess.Granted() {
		screen = protocol.RemoteDesktopPermGranted
	}
	if darwin.CheckAccess(false) {
		input = protocol.RemoteDesktopPermGranted
	}
	return screen, input
}

// RequestGrant asks as macOS does, which adds this program to the list in System Settings, and opens that list: macOS shows its own prompt for the screen only once, so after a refusal nothing else would happen.
func (b *macBackend) RequestGrant(grant string) error {
	screen, input := b.Permissions()
	pane := ""
	if grant != protocol.RemoteDesktopGrantScreen && input == protocol.RemoteDesktopPermDenied && !darwin.CheckAccess(true) {
		pane = "Privacy_Accessibility"
	}
	if grant != protocol.RemoteDesktopGrantInput && screen == protocol.RemoteDesktopPermDenied && loadCG() && !cg.request() {
		pane = "Privacy_ScreenCapture"
	}
	if pane == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), openSettingsTimeout)
	defer cancel()
	if err := exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?"+pane).Run(); err != nil {
		return fmt.Errorf("open System Settings on this computer: %w", err)
	}
	return nil
}

// CoreGraphics event types and buttons for a drag, which robotgo's Move does not post: it moves with no button, and apps then see no drag. Those of a press are for a click that goes on with a gesture.
const (
	cgEventLeftMouseDown     = 1
	cgEventLeftMouseUp       = 2
	cgEventRightMouseDown    = 3
	cgEventRightMouseUp      = 4
	cgEventOtherMouseDown    = 25
	cgEventOtherMouseUp      = 26
	cgEventLeftMouseDragged  = 6
	cgEventRightMouseDragged = 7
	cgEventOtherMouseDragged = 27
	cgHIDEventTap            = 0
	cgMouseEventClickState   = 1
)

func (*macBackend) MoveTo(x, y int, held string) error {
	if held == "" || !loadCG() {
		return darwin.Move(x, y)
	}
	typ, button := uint32(cgEventLeftMouseDragged), uint32(0)
	switch held {
	case protocol.RemoteButtonRight:
		typ, button = cgEventRightMouseDragged, 1
	case protocol.RemoteButtonMiddle:
		typ, button = cgEventOtherMouseDragged, 2
	}
	ev := cg.createMouse(0, typ, cgPoint{X: float64(x), Y: float64(y)}, button)
	if ev == 0 {
		return darwin.Move(x, y)
	}
	cg.post(cgHIDEventTap, ev)
	cg.release(ev)
	return nil
}

func (*macBackend) Button(button string, down bool, n int) error {
	switch {
	case n > 1:
		return countedButton(button, down, n)
	case down:
		return darwin.MouseDown(robotgoButton(button))
	}
	return darwin.MouseUp(robotgoButton(button))
}

func (*macBackend) Click(button string, first, last int) error {
	if first == 1 {
		return multiClick(robotgoButton(button), last)
	}
	for n := first; n <= last; n++ {
		if n > first {
			time.Sleep(clickPause)
		}
		if err := countedClick(button, n); err != nil {
			return err
		}
	}
	return nil
}

// multiClick posts the clicks from the first on, countedClick only the n-th, and countedButton only one half of that. Tests replace them, so that they do not click on this computer.
var (
	multiClick    = darwin.MultiClick
	countedClick  = postCountedClick
	countedButton = postCountedButton
)

// postCountedClick makes the n-th click of a gesture, whose events carry n: macOS does not count clicks by their time. robotgo's MultiClick always begins with the first.
func postCountedClick(button string, n int) error {
	for _, down := range []bool{true, false} {
		if err := postCountedButton(button, down, n); err != nil {
			return err
		}
	}
	return nil
}

func postCountedButton(button string, down bool, n int) error {
	press, release, number := uint32(cgEventLeftMouseDown), uint32(cgEventLeftMouseUp), uint32(0)
	switch button {
	case protocol.RemoteButtonRight:
		press, release, number = cgEventRightMouseDown, cgEventRightMouseUp, 1
	case protocol.RemoteButtonMiddle:
		press, release, number = cgEventOtherMouseDown, cgEventOtherMouseUp, 2
	}
	typ := release
	if down {
		typ = press
	}
	x, y := darwin.Location()
	ev := newClickEvent(typ, cgPoint{X: float64(x), Y: float64(y)}, number, n)
	if ev == 0 {
		return errors.New("macOS made no mouse event")
	}
	cg.post(cgHIDEventTap, ev)
	cg.release(ev)
	return nil
}

// newClickEvent makes an event of the n-th click, 0 when macOS refuses. The caller releases it.
func newClickEvent(typ uint32, at cgPoint, button uint32, n int) uintptr {
	if !loadCG() {
		return 0
	}
	ev := cg.createMouse(0, typ, at, button)
	if ev != 0 {
		cg.setInteger(ev, cgMouseEventClickState, int64(n))
	}
	return ev
}

func (*macBackend) Scroll(dx, dy int) error {
	// robotgo counts positive y up and positive x left.
	return darwin.Scroll(-dx, -dy)
}

func (*macBackend) Key(key string, modifiers []string, down, up bool) error {
	mods := robotgoModifiers(modifiers)
	switch {
	case down:
		return darwin.KeyToggle(robotgoKey(key), append([]any{"down"}, mods...)...)
	case up:
		return darwin.KeyToggle(robotgoKey(key), append([]any{"up"}, mods...)...)
	}
	return darwin.KeyTap(robotgoKey(key), mods...)
}

func (*macBackend) Type(text string) error { return darwin.TypeStr(text) }

// robotgoButton maps a protocol button to robotgo's name.
func robotgoButton(b string) string {
	switch b {
	case protocol.RemoteButtonRight:
		return "right"
	case protocol.RemoteButtonMiddle:
		return "center"
	}
	return "left"
}
