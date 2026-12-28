package screens

import "github.com/nsgo-dev/nsgo/core"

// followEnd keeps a conversation at its newest message, from the moment it opens, while the reader is at its end. Whoever scrolls up to read stays there until they come back to the end.
type followEnd struct {
	scroll core.Ref
	away   bool
	lastY  core.Points
}

// scrolled takes the scroll view's OnScroll.
func (f *followEnd) scrolled(e core.ScrollEvent) {
	switch {
	case e.Offset.Y+e.Size.Height >= e.ContentSize.Height-2:
		f.away = false
	case e.Offset.Y >= f.lastY-1 && e.Offset.Y <= f.lastY:
		// A trackpad moved slowly scrolls in steps of less than a point, which add up from where they began.
		return
	case e.Offset.Y < f.lastY:
		f.away = true
	}
	f.lastY = e.Offset.Y
}

// grown takes the OnLayout of what the scroll view holds.
func (f *followEnd) grown(core.Bounds) {
	if !f.away {
		f.scroll.ScrollToEnd(false)
	}
}

// toEnd goes to the newest message, as sending one does.
func (f *followEnd) toEnd() {
	f.away = false
	f.scroll.ScrollToEnd(false)
}
