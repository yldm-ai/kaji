//go:build darwin && !ios

package remotedesktop

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/go-vgo/robotgo/darwin"
	"golang.org/x/sync/errgroup"
)

const (
	// windowsReadTime bounds the list: an app that hangs lets every question run out.
	windowsReadTime = 4 * time.Second
	// regularApp is the activation policy of an app that is in the Dock.
	regularApp = 0
)

// axw is what the list of windows needs of the Accessibility API besides ax and axc.
var axw struct {
	once                                      sync.Once
	title, minimized, main, raise, no, dialog uintptr
}

func loadWindows() bool {
	if !loadControls() {
		return false
	}
	axw.once.Do(func() {
		for name, to := range map[string]*uintptr{"AXTitle": &axw.title, "AXMinimized": &axw.minimized, "AXMain": &axw.main, "AXRaise": &axw.raise, "AXDialog": &axw.dialog} {
			*to = axc.str(0, name, cfUTF8)
		}
		pooled(func() {
			// numberWithBool: hands out the constant that the system uses for false.
			axw.no = axc.retain(uintptr(objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("numberWithBool:"), false)))
		})
	})
	return true
}

// macWindowID finds a window again by its app, its title and its place in the app's list, as macOS has no public name for it. An app as a whole has no place.
func macWindowID(pid, place int, title string) string {
	return strconv.Itoa(pid) + ":" + strconv.Itoa(place) + ":" + title
}

func parseMacWindowID(id string) (pid, place int, title string, ok bool) {
	app, rest, _ := strings.Cut(id, ":")
	at, title, _ := strings.Cut(rest, ":")
	pid, err := strconv.Atoi(app)
	place, err2 := strconv.Atoi(at)
	return pid, place, title, err == nil && err2 == nil && pid > 0 && place >= wholeApp
}

// wholeApp is the place of an app that has no window to tell apart.
const wholeApp = -1

// placeOf finds the window that had title at place among the titles of now: windows change their order as they come to the front and their titles as they work.
func placeOf(titles []string, place int, title string) int {
	if place < len(titles) && titles[place] == title {
		return place
	}
	if i := slices.Index(titles, title); i >= 0 {
		return i
	}
	if place < len(titles) {
		return place
	}
	return -1
}

func (w macWindow) text(attr uintptr) string {
	var v uintptr
	if ax.get(uintptr(w), attr, &v) != 0 || v == 0 {
		return ""
	}
	defer ax.release(v)
	return cfText(v)
}

func (w macWindow) is(attr uintptr) bool {
	var v uintptr
	if ax.get(uintptr(w), attr, &v) != 0 || v == 0 {
		return false
	}
	defer ax.release(v)
	return axc.typeOf(v) == axc.boolType && ax.truth(v)
}

// listed reports whether a window belongs in the list: palettes, popovers and what an app keeps for itself do not.
func (w macWindow) listed() bool {
	if w.standard() {
		return true
	}
	var v uintptr
	if ax.get(uintptr(w), ax.subrole, &v) != 0 || v == 0 {
		return false
	}
	defer ax.release(v)
	return ax.equal(v, axw.dialog) && w.text(axw.title) != ""
}

// eachWindow calls fn with the listed windows of an app, which are gone after it.
func eachWindow(app uintptr, fn func(w macWindow)) {
	var list uintptr
	if ax.get(app, axc.windowsAttr, &list) != 0 || list == 0 {
		return
	}
	defer ax.release(list)
	if axc.typeOf(list) != axc.arrayType {
		return
	}
	for i := range axc.count(list) {
		w := macWindow(axc.index(list, i))
		ax.timeout(uintptr(w), axTimeout)
		if w.listed() {
			fn(w)
		}
	}
}

func (*macBackend) Windows() ([]Window, error) {
	if !loadWindows() {
		return nil, errNoWindows
	}
	var pids []int
	var front int
	pooled(func() {
		_, _, front = darwin.GetActiveApp()
		pids = windowOwners(front)
	})
	until := time.Now().Add(windowsReadTime)
	// Side by side, so that one that hangs holds up no other.
	lists := make([][]Window, len(pids))
	var asked errgroup.Group
	asked.SetLimit(8)
	for i, pid := range pids {
		asked.Go(func() error {
			pooled(func() { lists[i] = appWindows(pid, pid == front, until) })
			return nil
		})
	}
	_ = asked.Wait()
	return slices.Concat(lists...), nil
}

// appWindows are the windows of the app pid from front to back, or the app as a whole when it names none.
func appWindows(pid int, front bool, until time.Time) []Window {
	app, ok := appOf(pid)
	if !ok {
		return nil
	}
	whole := []Window{{ID: macWindowID(pid, wholeApp, ""), App: app.Name, Front: front}}
	el := ax.app(int32(pid))
	if el == 0 || time.Now().After(until) {
		return whole
	}
	defer ax.release(el)
	ax.timeout(el, axTimeout)
	var focused uintptr
	if front && ax.get(el, ax.focused, &focused) == 0 && focused != 0 {
		defer ax.release(focused)
	}
	var out []Window
	eachWindow(el, func(w macWindow) {
		if time.Now().After(until) {
			return
		}
		title := w.text(axw.title)
		at, _ := w.bounds()
		out = append(out, Window{ID: macWindowID(pid, len(out), title), App: app.Name, Title: title, Bounds: at,
			Front: focused != 0 && ax.equal(uintptr(w), focused), Minimized: w.is(axw.minimized)})
	})
	if len(out) == 0 {
		return whole
	}
	return out
}

// windowOwners are the processes with windows: the one in front, the ones on screen from front to back, then the apps of the Dock whose windows are minimized, hidden or on another desktop.
func windowOwners(front int) []int {
	var pids []int
	if front > 0 {
		pids = append(pids, front)
	}
	key := func(name string) objc.ID {
		return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), name)
	}
	layer, owner := key("kCGWindowLayer"), key("kCGWindowOwnerPID")
	add := func(options uint32, wanted func(pid int) bool) {
		list := axc.windows(options, 0)
		if list == 0 {
			return
		}
		defer ax.release(list)
		seen := map[int]bool{}
		for i := range axc.count(list) {
			info := objc.ID(axc.index(list, i))
			number := func(key objc.ID) int {
				return int(objc.Send[int32](info.Send(objc.RegisterName("objectForKey:"), key), objc.RegisterName("intValue")))
			}
			// The menu bar, the Dock and what floats over all windows are on other layers.
			if number(layer) != 0 {
				continue
			}
			pid := number(owner)
			if seen[pid] || slices.Contains(pids, pid) {
				continue
			}
			seen[pid] = true
			if wanted(pid) {
				pids = append(pids, pid)
			}
		}
	}
	add(cgOnScreenOnly|cgNoDesktop, func(int) bool { return true })
	add(cgNoDesktop, func(pid int) bool {
		app := objc.ID(objc.GetClass("NSRunningApplication")).Send(objc.RegisterName("runningApplicationWithProcessIdentifier:"), int32(pid))
		return app != 0 && objc.Send[int](app, objc.RegisterName("activationPolicy")) == regularApp
	})
	return pids
}

func (b *macBackend) ShowWindow(id string) (err error) {
	pid, place, title, ok := parseMacWindowID(id)
	if !ok {
		return ErrWindowGone
	}
	if !loadWindows() {
		return errNoWindows
	}
	pooled(func() {
		app, running := appOf(pid)
		el := ax.app(int32(pid))
		if !running || el == 0 {
			err = ErrWindowGone
			return
		}
		defer ax.release(el)
		ax.timeout(el, axTimeout)
		if place != wholeApp {
			var titles []string
			var windows []macWindow
			eachWindow(el, func(w macWindow) {
				titles = append(titles, w.text(axw.title))
				windows = append(windows, macWindow(axc.retain(uintptr(w))))
			})
			defer func() {
				for _, w := range windows {
					w.release()
				}
			}()
			at := placeOf(titles, place, title)
			if at < 0 {
				err = ErrWindowGone
				return
			}
			w := windows[at]
			if w.is(axw.minimized) {
				ax.set(uintptr(w), axw.minimized, axw.no)
			}
			switch code := axc.perform(uintptr(w), axw.raise); code {
			case 0, axUnsupportedAction:
			case axInvalidElement:
				err = ErrWindowGone
				return
			default:
				err = controlError(code)
				return
			}
			ax.set(uintptr(w), axw.main, axc.yes)
		}
		b.Activate(app)
	})
	return err
}
