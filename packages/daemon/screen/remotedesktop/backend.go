// Package remotedesktop lets a client see the daemon machine's screen and drive its pointer and keyboard: it captures a display, sends the rectangles that changed as JPEGs at the pace the client takes them, and posts the client's input through the OS.
package remotedesktop

import (
	"image"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Backend is the OS side: displays, capture, permissions and input. Pointer positions are in the OS's global input coordinates (points on macOS), as RemoteDisplay bounds are.
type Backend interface {
	// Supported says whether this machine can capture a screen at all, and why not.
	Supported() (bool, string)
	Displays() []protocol.RemoteDisplay
	// Capture returns display d's screen in pixels.
	Capture(d protocol.RemoteDisplay) (*image.RGBA, error)
	// Cursor is the pointer's position.
	Cursor() (x, y int)
	// Permissions reports the screen and input grants.
	Permissions() (screen, input string)
	// RequestGrant has the OS ask its user for a missing grant, protocol.RemoteDesktopGrantScreen or RemoteDesktopGrantInput, or for both when grant is empty.
	RequestGrant(grant string) error
	// MoveTo moves the pointer, dragging with held pressed when it is not empty.
	MoveTo(x, y int, held string) error
	// Button presses or releases a button. n is the press of a gesture it is, 2 for the second of a double click.
	Button(button string, down bool, n int) error
	// Click makes the clicks from first to last of one gesture: 1 and 2 are a double click, and 2 and 2 is the second click of one whose first was made already.
	Click(button string, first, last int) error
	// Scroll scrolls by wheel lines, positive to the right and down.
	Scroll(dx, dy int) error
	// Key presses (down), releases (up) or taps (neither) key with modifiers held.
	Key(key string, modifiers []string, down, up bool) error
	Type(text string) error
}

// unsupported is the backend of a platform without one.
type unsupported struct{ reason string }

func (u unsupported) Supported() (bool, string)        { return false, u.reason }
func (unsupported) Displays() []protocol.RemoteDisplay { return nil }
func (u unsupported) Capture(protocol.RemoteDisplay) (*image.RGBA, error) {
	return nil, errUnsupported(u.reason)
}
func (unsupported) Cursor() (int, int) { return -1, -1 }
func (unsupported) Permissions() (string, string) {
	return protocol.RemoteDesktopPermDenied, protocol.RemoteDesktopPermDenied
}
func (u unsupported) RequestGrant(string) error              { return errUnsupported(u.reason) }
func (u unsupported) MoveTo(int, int, string) error          { return errUnsupported(u.reason) }
func (u unsupported) Button(string, bool, int) error         { return errUnsupported(u.reason) }
func (u unsupported) Click(string, int, int) error           { return errUnsupported(u.reason) }
func (u unsupported) Scroll(int, int) error                  { return errUnsupported(u.reason) }
func (u unsupported) Key(string, []string, bool, bool) error { return errUnsupported(u.reason) }
func (u unsupported) Type(string) error                      { return errUnsupported(u.reason) }

type errUnsupported string

func (e errUnsupported) Error() string { return "remote desktop is not supported here: " + string(e) }

// clickPause is the time between two clicks of one gesture, the same as robotgo leaves between those of a double click.
const clickPause = 50 * time.Millisecond

// clickTimes makes clicks clicks with click, which makes one or a double click, as robotgo's does on X11 and Windows. Programs there count the clicks by the time between them.
func clickTimes(clicks int, click func(double bool) error) error {
	for clicks > 0 {
		if err := click(clicks > 1); err != nil {
			return err
		}
		if clicks -= 2; clicks > 0 {
			time.Sleep(clickPause)
		}
	}
	return nil
}

// robotgoModifiers maps protocol modifiers to robotgo's key names.
func robotgoModifiers(mods []string) []any {
	out := make([]any, 0, len(mods))
	for _, m := range mods {
		switch m {
		case protocol.RemoteModShift:
			out = append(out, "shift")
		case protocol.RemoteModCtrl:
			out = append(out, "ctrl")
		case protocol.RemoteModAlt:
			out = append(out, "alt")
		case protocol.RemoteModMeta:
			out = append(out, "cmd")
		}
	}
	return out
}

// robotgoKey maps a protocol key to robotgo's name: named keys keep theirs, a single character is itself lowercased, as robotgo takes letters and adds shift for capitals itself.
func robotgoKey(key string) string {
	switch key {
	case protocol.RemoteKeyEscape:
		return "esc"
	case protocol.RemoteKeyPageUp:
		return "pageup"
	case protocol.RemoteKeyPageDown:
		return "pagedown"
	}
	return key
}
