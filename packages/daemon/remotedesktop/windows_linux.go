//go:build linux && !android

package remotedesktop

import (
	"image"
	"slices"
	"strconv"

	"github.com/go-vgo/robotgo/x11"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgbutil"
	"github.com/jezek/xgbutil/ewmh"
	"github.com/jezek/xgbutil/icccm"
	"github.com/jezek/xgbutil/xwindow"
)

// Windows reads the list that the window manager keeps.
func (x11Backend) Windows() ([]Window, error) {
	x, err := xgbutil.NewConn()
	if err != nil {
		return nil, err
	}
	defer x.Conn().Close()
	ids, err := ewmh.ClientListStackingGet(x)
	if err != nil {
		// Some window managers keep only the list in the order of opening.
		if ids, err = ewmh.ClientListGet(x); err != nil {
			return nil, errNoWindows
		}
	}
	slices.Reverse(ids)
	front, _ := ewmh.ActiveWindowGet(x)
	out := make([]Window, 0, len(ids))
	for _, id := range ids {
		if w, ok := x11Window(x, id); ok {
			w.Front = id == front
			out = append(out, w)
		}
	}
	return out, nil
}

// x11Window describes window id. ok is false for a panel, a desktop and what asks to be left out of taskbars.
func x11Window(x *xgbutil.XUtil, id xproto.Window) (w Window, ok bool) {
	kinds, _ := ewmh.WmWindowTypeGet(x, id)
	if len(kinds) > 0 && !slices.Contains(kinds, "_NET_WM_WINDOW_TYPE_NORMAL") && !slices.Contains(kinds, "_NET_WM_WINDOW_TYPE_DIALOG") {
		return w, false
	}
	states, _ := ewmh.WmStateGet(x, id)
	if slices.Contains(states, "_NET_WM_STATE_SKIP_TASKBAR") {
		return w, false
	}
	w = Window{ID: strconv.FormatUint(uint64(id), 10), Minimized: slices.Contains(states, "_NET_WM_STATE_HIDDEN")}
	if w.Title, _ = ewmh.WmNameGet(x, id); w.Title == "" {
		w.Title, _ = icccm.WmNameGet(x, id)
	}
	if class, err := icccm.WmClassGet(x, id); err == nil {
		w.App = class.Class
	}
	if w.App == "" && w.Title == "" {
		return w, false
	}
	if at, err := xwindow.New(x, id).DecorGeometry(); err == nil {
		w.Bounds = image.Rect(at.X(), at.Y(), at.X()+at.Width(), at.Y()+at.Height())
	}
	return w, true
}

func (b x11Backend) ShowWindow(id string) error {
	n, err := strconv.ParseUint(id, 10, 32)
	if err != nil || n == 0 {
		return ErrWindowGone
	}
	list, err := b.Windows()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(w Window) bool { return w.ID == id }) {
		return ErrWindowGone
	}
	return x11.ActivePid(int(n), true)
}
