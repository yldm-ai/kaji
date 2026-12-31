package remotedesktop

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// clickSlop is how far apart, in the coordinates of the displays, two clicks of a gesture may be. Programs allow about as much.
const clickSlop = 5

// doubleClickTime is how soon a click follows another for the programs here to count them together, the shortest that is usual. Tests lengthen it, because a busy computer is slower.
var doubleClickTime = 400 * time.Millisecond

// viewerClicks tells what of a viewer's click has been made already. A viewer sends a click for each press, with how many followed each other so far: a double click is a click of 1 and one of 2.
type viewerClicks struct {
	button string
	x, y   int
	clicks int
	at     time.Time
	in     protocol.RemoteDesktopInput
}

// next returns the input to apply on d for in, and which click of its gesture is the first to make: 1 for all of them, in.Clicks when the others were made for the inputs before it. Those that came late or elsewhere do not count, as the programs here take them for another gesture.
func (v *viewerClicks) next(d protocol.RemoteDisplay, in protocol.RemoteDesktopInput, now time.Time) (protocol.RemoteDesktopInput, int) {
	switch in.Kind {
	case protocol.RemoteInputClick:
	case protocol.RemoteInputMove:
		return in, 1
	default:
		*v = viewerClicks{}
		return in, 1
	}
	x, y := pointOn(d, in)
	if in.Clicks > 1 && in.Clicks == v.clicks+1 && buttonOf(in.Button) == v.button && now.Sub(v.at) < doubleClickTime && max(x-v.x, v.x-x, y-v.y, v.y-y) <= clickSlop {
		// At the same point as before, so that no program takes it for a click elsewhere.
		in.X, in.Y = v.in.X, v.in.Y
		v.clicks, v.at = in.Clicks, now
		return in, in.Clicks
	}
	*v = viewerClicks{button: buttonOf(in.Button), x: x, y: y, clicks: max(in.Clicks, 1), at: now, in: in}
	return in, 1
}
