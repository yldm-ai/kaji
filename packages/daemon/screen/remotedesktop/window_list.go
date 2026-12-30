package remotedesktop

import (
	"errors"
	"image"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrWindowGone is a window that was closed since the list was read.
var ErrWindowGone = errors.New("this window is not open any more")

var errNoWindows = errors.New("this computer cannot list its windows")

// maxWindowTitle cuts a title, which a page in a browser can make as long as it likes.
const maxWindowTitle = 200

// Window is an open window, or an app as a whole.
type Window struct {
	// ID finds the window again while it is open, also after its title changed.
	ID, App, Title string
	Bounds         image.Rectangle
	Front          bool
	Minimized      bool
}

// WindowsBackend is a Backend that knows the open windows of all apps.
type WindowsBackend interface {
	// Windows lists them, the ones that were in front last first.
	Windows() ([]Window, error)
	// ShowWindow brings one to the front, out of the Dock or the taskbar if it is there. It returns ErrWindowGone when there is none.
	ShowWindow(id string) error
}

// CanListWindows reports whether the backend knows the open windows.
func (s *Service) CanListWindows() bool {
	_, ok := s.opts.Backend.(WindowsBackend)
	return ok
}

// windows is the backend for the windows, for a client that may see and control the screen: their titles tell as much as a picture of them.
func (s *Service) windows() (WindowsBackend, error) {
	if err := s.Admit(); err != nil {
		return nil, err
	}
	b, ok := s.opts.Backend.(WindowsBackend)
	if !ok {
		return nil, errNoWindows
	}
	return b, s.inputGranted()
}

// Windows lists the open windows.
func (s *Service) Windows() ([]protocol.RemoteWindow, error) {
	b, err := s.windows()
	if err != nil {
		return nil, err
	}
	list, err := b.Windows()
	if err != nil {
		return nil, err
	}
	displays := s.opts.Backend.Displays()
	out := make([]protocol.RemoteWindow, 0, len(list))
	for _, w := range list {
		title := []rune(strings.Join(strings.Fields(strings.ToValidUTF8(w.Title, "")), " "))
		if len(title) > maxWindowTitle {
			title = append(title[:maxWindowTitle:maxWindowTitle], '…')
		}
		shown := protocol.RemoteWindow{ID: w.ID, App: w.App, Title: string(title), Front: w.Front, Minimized: w.Minimized}
		middle := w.Bounds.Min.Add(w.Bounds.Size().Div(2))
		for _, d := range displays {
			if !w.Bounds.Empty() && middle.In(image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height)) {
				shown.DisplayID = &d.ID
				break
			}
		}
		out = append(out, shown)
	}
	return out, nil
}

// ShowWindow brings a window of the list to the front.
func (s *Service) ShowWindow(id string) error {
	b, err := s.windows()
	if err != nil {
		return err
	}
	// One at a time with the input, so that a key pressed before goes where it was meant to.
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	return b.ShowWindow(id)
}
