//go:build !js

package state

import (
	"errors"
	"image"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// slowWindows is a computer with two displays and a window on each, which takes until ready is closed to bring one to the front.
type slowWindows struct {
	remotedesktop.Backend
	asked, ready chan struct{}

	mu      sync.Mutex
	windows []remotedesktop.Window
}

func (s *slowWindows) Supported() (bool, string) { return true, "" }
func (s *slowWindows) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{Width: 800, Height: 500, Scale: 1, Primary: true}, {ID: 1, X: 800, Width: 800, Height: 500, Scale: 1}}
}
func (s *slowWindows) Capture(protocol.RemoteDisplay) (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, 8, 5)), nil
}
func (s *slowWindows) Cursor() (int, int) { return 0, 0 }
func (s *slowWindows) Permissions() (string, string) {
	return protocol.RemoteDesktopPermGranted, protocol.RemoteDesktopPermGranted
}
func (s *slowWindows) RequestGrant(string) error { return errors.New("not asked for") }

func (s *slowWindows) Windows() ([]remotedesktop.Window, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.windows), nil
}

func (s *slowWindows) ShowWindow(id string) error {
	s.asked <- struct{}{}
	<-s.ready
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.windows, func(w remotedesktop.Window) bool { return w.ID == id }) {
		return remotedesktop.ErrWindowGone
	}
	for i := range s.windows {
		s.windows[i].Front = s.windows[i].ID == id
	}
	return nil
}

// TestAWindowIsShownWhileTheListIsReadAgain has the status of the host read the list again between a press on a window and the answer to it: the picture still goes to the window's display, and a window that is gone is still said to be.
func TestAWindowIsShownWhileTheListIsReadAgain(t *testing.T) {
	for id, shows := range map[string]func(s *AppState) bool{
		"2":    func(s *AppState) bool { return s.RemoteDesktop.DisplayID.GetUntracked() == 1 },
		"gone": func(s *AppState) bool { return s.Toasts.Waiting() == 1 },
	} {
		t.Run(id, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
			screen := &slowWindows{asked: make(chan struct{}, 1), ready: make(chan struct{}), windows: []remotedesktop.Window{
				{ID: "1", App: "Editor", Bounds: image.Rect(10, 10, 400, 300), Front: true},
				{ID: "2", App: "Terminal", Bounds: image.Rect(810, 10, 1200, 300)},
			}}
			release := sync.OnceFunc(func() { close(screen.ready) })
			d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			t.Cleanup(release)
			cfg := d.Config()
			cfg.RemoteDesktop = true
			var s *AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = NewAppState(cx, BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
				return core.View{}
			}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
			app.WaitUntil(20*time.Second, s.RemoteDesktop.Supported)
			if _, err := s.Client().SetDaemonConfig(t.Context(), cfg); err != nil {
				t.Fatal(err)
			}
			countToasts(s)
			windows := s.RemoteDesktop.Windows
			s.RemoteDesktop.Open.Set(true)
			windows.Load()
			app.WaitUntil(10*time.Second, func() bool { return len(windows.List.GetUntracked()) == 2 })
			windows.Show(protocol.RemoteWindow{ID: id})
			<-screen.asked
			windows.Load()
			release()
			app.WaitUntil(10*time.Second, func() bool { return shows(s) })
			app.WaitUntil(10*time.Second, func() bool {
				list := windows.List.GetUntracked()
				return len(list) == 2 && list[1].Front == (id == "2")
			})
		})
	}
}
