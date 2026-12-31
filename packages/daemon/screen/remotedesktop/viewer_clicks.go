package remotedesktop

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// clickSlop is how far apart, in the coordinates of the displays, two clicks of a gesture may be. Programs allow about as much.
const clickSlop = 5

// doubleClickTime is how soon a click follows another for the programs here to count them together, the shortest that is usual. Tests lengthen it, because a busy computer is slower.
var doubleClickTime = 400 * time.Millisecond

// pressTime is how soon a press follows another to be one gesture with it, which is what macOS begins with. Only there does it count.
var pressTime = 500 * time.Millisecond

// viewerClicks tells what of a viewer's click has been made already. A viewer sends a click for each press, with how many followed each other so far: a double click is a click of 1 and one of 2.
type viewerClicks struct {
	button string
	x, y   int
	clicks int
	at     time.Time
	in     protocol.RemoteDesktopInput

	press viewerPress
}

// viewerPress is the last press of a viewer with a mouse, who sends each press and release without saying how many followed each other.
type viewerPress struct {
	button string
	x, y   int
	n      int
	at     time.Time
}

// next returns the input to apply on d for in, and which click of its gesture is the first to make: 1 for all of them, in.Clicks when the others were made for the inputs before it. For a press or a release it is the click that this belongs to. Those that came late or elsewhere do not count, as the programs here take them for another gesture.
func (v *viewerClicks) next(d protocol.RemoteDisplay, in protocol.RemoteDesktopInput, now time.Time) (protocol.RemoteDesktopInput, int) {
	switch in.Kind {
	case protocol.RemoteInputClick:
	case protocol.RemoteInputMove:
		return in, 1
	case protocol.RemoteInputDown, protocol.RemoteInputUp:
		*v = viewerClicks{press: v.press}
		x, y := pointOn(d, in)
		return in, v.press.next(in, x, y, now)
	default:
		// A key held during a double click does not part its presses.
		*v = viewerClicks{press: v.press}
		return in, 1
	}
	x, y := pointOn(d, in)
	if in.Clicks > 1 && in.Clicks == v.clicks+1 && buttonOf(in.Button) == v.button && now.Sub(v.at) < doubleClickTime && near(x, y, v.x, v.y) {
		// At the same point as before, so that no program takes it for a click elsewhere.
		in.X, in.Y = v.in.X, v.in.Y
		v.clicks, v.at = in.Clicks, now
		return in, in.Clicks
	}
	*v = viewerClicks{button: buttonOf(in.Button), x: x, y: y, clicks: max(in.Clicks, 1), at: now, in: in}
	return in, 1
}

// next returns which click of its gesture the press or release in at x, y belongs to.
func (p *viewerPress) next(in protocol.RemoteDesktopInput, x, y int, now time.Time) int {
	button := buttonOf(in.Button)
	same := p.n > 0 && button == p.button && near(x, y, p.x, p.y)
	if in.Kind == protocol.RemoteInputUp {
		n := max(p.n, 1)
		if !same {
			// A drag, or a button that was not pressed last: the next press begins anew.
			*p = viewerPress{}
		}
		return n
	}
	n := 1
	if same && now.Sub(p.at) < pressTime {
		n = p.n + 1
	}
	*p = viewerPress{button: button, x: x, y: y, n: n, at: now}
	return n
}

func near(x, y, x2, y2 int) bool { return max(x-x2, x2-x, y-y2, y2-y) <= clickSlop }
