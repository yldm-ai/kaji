//go:build windows

package remotedesktop

import (
	"image"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/go-vgo/robotgo/win"
	"golang.org/x/sys/windows"
)

var (
	user32         = windows.NewLazySystemDLL("user32.dll")
	getWindowText  = user32.NewProc("GetWindowTextW")
	getWindowRect  = user32.NewProc("GetWindowRect")
	getWindow      = user32.NewProc("GetWindow")
	getWindowLong  = user32.NewProc("GetWindowLongW")
	isIconicWindow = user32.NewProc("IsIconic")
)

const (
	gwOwner = 4
	// gwlExStyle is the index -20.
	gwlExStyle     = ^uintptr(19)
	exToolWindow   = 0x80
	maxWindowChars = 512
)

// winWindows collects the handles of one EnumWindows. Go keeps a callback for good, so there is only one.
var winWindows struct {
	mu       sync.Mutex
	callback uintptr
	handles  []windows.HWND
}

// winList are the windows that the taskbar shows, from front to back.
func winList() ([]windows.HWND, error) {
	l := &winWindows
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.callback == 0 {
		l.callback = windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
			if winListed(h) {
				winWindows.handles = append(winWindows.handles, h)
			}
			return 1
		})
	}
	l.handles = nil
	if err := windows.EnumWindows(l.callback, nil); err != nil {
		return nil, err
	}
	return l.handles, nil
}

func winListed(h windows.HWND) bool {
	if !windows.IsWindowVisible(h) || winTitle(h) == "" {
		return false
	}
	if owner, _, _ := getWindow.Call(uintptr(h), gwOwner); owner != 0 {
		return false
	}
	if style, _, _ := getWindowLong.Call(uintptr(h), gwlExStyle); style&exToolWindow != 0 {
		return false
	}
	// Apps of the Store keep windows that exist but are not shown.
	var cloaked uint32
	err := windows.DwmGetWindowAttribute(h, windows.DWMWA_CLOAKED, unsafe.Pointer(&cloaked), uint32(unsafe.Sizeof(cloaked)))
	return err != nil || cloaked == 0
}

func winTitle(h windows.HWND) string {
	buf := make([]uint16, maxWindowChars)
	n, _, _ := getWindowText.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func (winBackend) Windows() ([]Window, error) {
	handles, err := winList()
	if err != nil {
		return nil, err
	}
	front, out := windows.GetForegroundWindow(), make([]Window, 0, len(handles))
	for _, h := range handles {
		w := Window{ID: strconv.FormatUint(uint64(h), 10), Title: winTitle(h), Front: h == front}
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(h, &pid); err == nil {
			name, _ := win.FindName(int(pid))
			w.App = strings.TrimSuffix(name, filepath.Ext(name))
		}
		iconic, _, _ := isIconicWindow.Call(uintptr(h))
		if w.Minimized = iconic != 0; !w.Minimized {
			var r windows.Rect
			if ok, _, _ := getWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r))); ok != 0 {
				w.Bounds = image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
			}
		}
		out = append(out, w)
	}
	return out, nil
}

func (winBackend) ShowWindow(id string) error {
	handles, err := winList()
	if err != nil {
		return err
	}
	for _, h := range handles {
		if strconv.FormatUint(uint64(h), 10) == id {
			return win.ActivePid(int(h), true)
		}
	}
	return ErrWindowGone
}
