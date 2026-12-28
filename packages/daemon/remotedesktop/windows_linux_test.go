//go:build linux && !android

package remotedesktop

import (
	"bufio"
	"errors"
	"image"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgbutil"
	"github.com/jezek/xgbutil/ewmh"
	"github.com/jezek/xgbutil/icccm"
	"github.com/jezek/xgbutil/xprop"
	"github.com/jezek/xgbutil/xwindow"
)

// TestX11Windows is the window manager of an X server of its own.
func TestX11Windows(t *testing.T) {
	xvfb, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("no Xvfb")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.Command(xvfb, "-displayfd", "3", "-screen", "0", "800x600x24", "-nolisten", "tcp")
	cmd.ExtraFiles = []*os.File{w}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	w.Close()
	_ = r.SetReadDeadline(time.Now().Add(20 * time.Second))
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DISPLAY", ":"+strings.TrimSpace(line))
	x, err := xgbutil.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer x.Conn().Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := (x11Backend{}).Windows(); !errors.Is(err, errNoWindows) {
		t.Fatalf("without a window manager: %v", err)
	}
	root := xwindow.New(x, x.RootWin())
	must(root.Listen(xproto.EventMaskSubstructureNotify))
	add := func(app, title, kind string, states ...string) xproto.Window {
		t.Helper()
		win, err := xwindow.Generate(x)
		must(err)
		must(win.CreateChecked(x.RootWin(), 30, 40, 200, 100, 0))
		win.Map()
		must(ewmh.WmNameSet(x, win.Id, title))
		must(icccm.WmClassSet(x, win.Id, &icccm.WmClass{Instance: app, Class: app}))
		must(ewmh.WmWindowTypeSet(x, win.Id, []string{"_NET_WM_WINDOW_TYPE_" + kind}))
		must(ewmh.WmStateSet(x, win.Id, states))
		return win.Id
	}
	panel := add("Panel", "panel", "DOCK")
	mail := add("Mail", "Inbox 日本", "NORMAL", "_NET_WM_STATE_HIDDEN")
	pager := add("Pager", "pager", "NORMAL", "_NET_WM_STATE_SKIP_TASKBAR")
	editor := add("Editor", "main.go", "NORMAL")
	must(ewmh.ClientListStackingSet(x, []xproto.Window{panel, mail, pager, editor}))
	must(ewmh.ActiveWindowSet(x, editor))
	list, err := x11Backend{}.Windows()
	must(err)
	id := func(w xproto.Window) string { return strconv.FormatUint(uint64(w), 10) }
	at := image.Rect(30, 40, 230, 140)
	want := []Window{{ID: id(editor), App: "Editor", Title: "main.go", Bounds: at, Front: true}, {ID: id(mail), App: "Mail", Title: "Inbox 日本", Bounds: at, Minimized: true}}
	if !slices.Equal(list, want) {
		t.Fatalf("list = %+v, want %+v", list, want)
	}
	for _, gone := range []string{"", "x", "0", id(panel), "123456"} {
		if err := (x11Backend{}).ShowWindow(gone); !errors.Is(err, ErrWindowGone) {
			t.Fatalf("shows %q: %v", gone, err)
		}
	}
	must(x11Backend{}.ShowWindow(id(mail)))
	asked, err := xprop.Atm(x, "_NET_ACTIVE_WINDOW")
	must(err)
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		ev, _ := x.Conn().PollForEvent()
		if msg, ok := ev.(xproto.ClientMessageEvent); ok && msg.Type == asked {
			if msg.Window != mail {
				t.Fatalf("asked for window %d, want %d", msg.Window, mail)
			}
			return
		}
	}
	t.Fatal("the window manager was not asked")
}
