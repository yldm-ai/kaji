//go:build darwin && !ios

package windowshot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// Supported reports whether Front works on this platform.
const Supported = true

// CGWindowListCopyWindowInfo's options, and the sharing state of a window that is kept out of pictures.
const (
	onScreenOnly    = 1 << 0
	withoutDesktop  = 1 << 4
	sharingStateOff = 0
)

type windowObjCCache struct {
	clsNSAutoreleasePool objc.Class
	clsNSString          objc.Class

	selNew                  objc.SEL
	selDrain                objc.SEL
	selRelease              objc.SEL
	selRetain               objc.SEL
	selStringWithUTF8String objc.SEL
	selCount                objc.SEL
	selObjectAtIndex        objc.SEL
	selObjectForKey         objc.SEL
	selIntValue             objc.SEL
	selDoubleValue          objc.SEL
	selUTF8String           objc.SEL

	keyBounds       objc.ID
	keyNumber       objc.ID
	keyOwnerPID     objc.ID
	keyLayer        objc.ID
	keySharingState objc.ID
	keyOwnerName    objc.ID
	keyWidth        objc.ID
	keyHeight       objc.ID

	sendID0     func(objc.ID, objc.SEL) objc.ID
	sendID1ID   func(objc.ID, objc.SEL, objc.ID) objc.ID
	sendID1Uint func(objc.ID, objc.SEL, uint) objc.ID
	sendID1Str  func(objc.ID, objc.SEL, string) objc.ID
	sendUint0   func(objc.ID, objc.SEL) uint
	sendInt32_0 func(objc.ID, objc.SEL) int32
	sendFloat0  func(objc.ID, objc.SEL) float64
	sendStr0    func(objc.ID, objc.SEL) string
}

var (
	loadOnce    sync.Once
	loadErr     error
	listWindows func(options, relativeTo uint32) objc.ID
	woc         windowObjCCache
)

func load() error {
	loadOnce.Do(func() {
		if _, loadErr = purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); loadErr != nil {
			return
		}
		lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			loadErr = err
			return
		}
		purego.RegisterLibFunc(&listWindows, lib, "CGWindowListCopyWindowInfo")

		libobjc, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			loadErr = err
			return
		}
		msgSendSym, err := purego.Dlsym(libobjc, "objc_msgSend")
		if err != nil {
			loadErr = err
			return
		}
		purego.RegisterFunc(&woc.sendID0, msgSendSym)
		purego.RegisterFunc(&woc.sendID1ID, msgSendSym)
		purego.RegisterFunc(&woc.sendID1Uint, msgSendSym)
		purego.RegisterFunc(&woc.sendID1Str, msgSendSym)
		purego.RegisterFunc(&woc.sendUint0, msgSendSym)
		purego.RegisterFunc(&woc.sendInt32_0, msgSendSym)
		purego.RegisterFunc(&woc.sendFloat0, msgSendSym)
		purego.RegisterFunc(&woc.sendStr0, msgSendSym)

		woc.clsNSAutoreleasePool = objc.GetClass("NSAutoreleasePool")
		woc.clsNSString = objc.GetClass("NSString")
		woc.selNew = objc.RegisterName("new")
		woc.selDrain = objc.RegisterName("drain")
		woc.selRelease = objc.RegisterName("release")
		woc.selRetain = objc.RegisterName("retain")
		woc.selStringWithUTF8String = objc.RegisterName("stringWithUTF8String:")
		woc.selCount = objc.RegisterName("count")
		woc.selObjectAtIndex = objc.RegisterName("objectAtIndex:")
		woc.selObjectForKey = objc.RegisterName("objectForKey:")
		woc.selIntValue = objc.RegisterName("intValue")
		woc.selDoubleValue = objc.RegisterName("doubleValue")
		woc.selUTF8String = objc.RegisterName("UTF8String")

		retainKey := func(s string) objc.ID {
			return woc.sendID0(woc.sendID1Str(objc.ID(woc.clsNSString), woc.selStringWithUTF8String, s), woc.selRetain)
		}
		woc.keyBounds = retainKey("kCGWindowBounds")
		woc.keyNumber = retainKey("kCGWindowNumber")
		woc.keyOwnerPID = retainKey("kCGWindowOwnerPID")
		woc.keyLayer = retainKey("kCGWindowLayer")
		woc.keySharingState = retainKey("kCGWindowSharingState")
		woc.keyOwnerName = retainKey("kCGWindowOwnerName")
		woc.keyWidth = retainKey("Width")
		woc.keyHeight = retainKey("Height")
	})
	return loadErr
}

// windows lists what is on the screen, front to back. The system tells it without the Screen Recording permission, all but the windows' titles.
func windows() ([]onScreen, error) {
	if err := load(); err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	c := &woc
	pool := c.sendID0(objc.ID(c.clsNSAutoreleasePool), c.selNew)
	defer c.sendID0(pool, c.selDrain)
	list := listWindows(onScreenOnly|withoutDesktop, 0)
	if list == 0 {
		return nil, errors.New("macOS did not list the windows")
	}
	defer c.sendID0(list, c.selRelease)
	intField := func(d, key objc.ID) int {
		v := c.sendID1ID(d, c.selObjectForKey, key)
		if v == 0 {
			return 0
		}
		return int(c.sendInt32_0(v, c.selIntValue))
	}
	floatField := func(d, key objc.ID) float64 {
		if d == 0 {
			return 0
		}
		v := c.sendID1ID(d, c.selObjectForKey, key)
		if v == 0 {
			return 0
		}
		return c.sendFloat0(v, c.selDoubleValue)
	}
	count := c.sendUint0(list, c.selCount)
	out := make([]onScreen, 0, count)
	for i := range count {
		d := c.sendID1Uint(list, c.selObjectAtIndex, i)
		frame := c.sendID1ID(d, c.selObjectForKey, c.keyBounds)
		w := onScreen{
			number:  intField(d, c.keyNumber),
			pid:     intField(d, c.keyOwnerPID),
			layer:   intField(d, c.keyLayer),
			width:   floatField(frame, c.keyWidth),
			height:  floatField(frame, c.keyHeight),
			private: intField(d, c.keySharingState) == sharingStateOff,
		}
		if name := c.sendID1ID(d, c.selObjectForKey, c.keyOwnerName); name != 0 {
			w.app = c.sendStr0(name, c.selUTF8String)
		}
		out = append(out, w)
	}
	return out, nil
}

// Front takes a picture of the window in front, without its shadow. front is the process ID of the app in front, 0 when it is not known. It needs the Screen Recording permission and waits for the system, so call it off the UI goroutine.
func Front(ctx context.Context, front int) (Picture, error) {
	all, err := windows()
	if err != nil {
		return Picture{}, err
	}
	w, err := pick(all, front, os.Getpid())
	if err != nil {
		return Picture{}, err
	}
	dir, err := os.MkdirTemp("", "kaji-window-")
	if err != nil {
		return Picture{}, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "window.png")
	// screencapture is macOS's own, uses the permission of the app that runs it, and now and then succeeds without writing a file while the window redraws.
	for range 2 {
		if err := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-o", "-l", strconv.Itoa(w.number), "-t", "png", file).Run(); err != nil {
			return Picture{}, fmt.Errorf("take a picture of %s: %w", w.app, err)
		}
		data, err := os.ReadFile(file)
		if err == nil && len(data) > 0 {
			return Picture{App: w.app, PNG: data}, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Picture{}, err
		}
	}
	return Picture{}, ErrNoWindow
}
