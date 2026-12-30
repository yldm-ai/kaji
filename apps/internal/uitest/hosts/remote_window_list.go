package hosts

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeWindowScreen is a fakeHostScreen with a second display beside it and a few open windows.
type fakeWindowScreen struct {
	fakeHostScreen
	windows []remotedesktop.Window
	// closing is a window that somebody closes just before it would come to the front.
	closing string
}

func (f *fakeWindowScreen) Displays() []protocol.RemoteDisplay {
	return append(f.fakeHostScreen.Displays(), protocol.RemoteDisplay{ID: 1, X: 800, Width: 800, Height: 500, Scale: 1})
}

func (f *fakeWindowScreen) Windows() ([]remotedesktop.Window, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.windows), nil
}

func (f *fakeWindowScreen) ShowWindow(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == f.closing {
		f.windows = slices.DeleteFunc(f.windows, func(w remotedesktop.Window) bool { return w.ID == id })
	}
	i := slices.IndexFunc(f.windows, func(w remotedesktop.Window) bool { return w.ID == id })
	if i < 0 {
		return remotedesktop.ErrWindowGone
	}
	w := f.windows[i]
	f.windows = slices.Insert(slices.Delete(f.windows, i, i+1), 0, w)
	for i := range f.windows {
		f.windows[i].Front = i == 0
	}
	f.windows[0].Minimized = false
	return nil
}

func (f *fakeWindowScreen) closeWhenAsked(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closing = id
}

// RemoteDesktopShowsWindows picks an open window of the host on the phone: it comes to the front there and into the picture, also from another display, which the bar's button changes as well, and a window closed since is said to be gone.
func RemoteDesktopShowsWindows(t *testing.T) {
	first, second := image.Rect(60, 70, 470, 360), image.Rect(900, 70, 1300, 360)
	screen := &fakeWindowScreen{windows: []remotedesktop.Window{
		{ID: "1", App: "Editor", Title: "invoice.go · payments", Bounds: first, Front: true},
		{ID: "2", App: "Browser", Title: "Checkout flow: how the payment page behaves on small screens and slow networks", Bounds: first},
		{ID: "3", App: "Terminal", Title: "go test ./...", Bounds: second},
		{ID: "4", App: "Notes", Title: "Release plan", Bounds: second, Minimized: true},
		{ID: "5", App: "Music"},
	}}
	ui, d, app := startAppOnScreen(t, core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 390, 844, screen)
	ui.WaitUntil(10*time.Second, app.RemoteDesktop.Supported)
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	ui.Post(app.RemoteDesktop.Show)
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)
	open := func() {
		t.Helper()
		ui.WaitFor("id:remote-desktop-windows", 5*time.Second)
		ui.Press("id:remote-desktop-windows")
		ui.WaitFor("id:remote-window-0", 5*time.Second)
		ui.Settle()
	}
	front := func() string {
		if list, _ := screen.Windows(); len(list) > 0 {
			return list[0].App
		}
		return ""
	}
	display := func() int { return fixture.ReadState(ui, app.RemoteDesktop.DisplayID.GetUntracked) }

	// The bar of a phone has room for the host's name beside its buttons.
	if w := ui.Find("id:relay-channel").Bounds().Size.Width; w < 150 {
		t.Fatalf("the host's name has %v points", w)
	}
	open()
	shotBothThemes(t, ui, app, ui, "remote-desktop-windows-phone")
	ui.Press("id:remote-window-1")
	ui.WaitUntil(5*time.Second, func() bool { return front() == "Browser" })
	fixture.WaitState(t, ui, 5*time.Second, func() bool { return app.RemoteDesktop.Windows.List.Get()[0].App == "Browser" })
	if display() != 0 {
		t.Fatalf("a window on the shown display changed it to %d", display())
	}

	// The terminal is on the other display, so the picture goes there.
	open()
	ui.Press("id:remote-window-2")
	ui.WaitUntil(5*time.Second, func() bool { return front() == "Terminal" && display() == 1 })
	ui.WaitFor("id:remote-desktop-frame", 10*time.Second)

	ui.Press("id:remote-desktop-display")
	ui.WaitFor("id:remote-display-0", 5*time.Second)
	ui.Settle()
	shotBothThemes(t, ui, app, ui, "remote-desktop-displays-phone")
	ui.Press("id:remote-display-0")
	ui.WaitUntil(5*time.Second, func() bool { return display() == 0 })

	// Closed any earlier, the window could leave the open menu before the press.
	screen.closeWhenAsked("4")
	open()
	ui.Press("text:Release plan")
	ui.WaitFor("text:this window is not open any more", 5*time.Second)
	fixture.WaitState(t, ui, 5*time.Second, func() bool { return len(app.RemoteDesktop.Windows.List.Get()) == 4 })
	if front() != "Terminal" {
		t.Fatalf("%s is in front", front())
	}
}
