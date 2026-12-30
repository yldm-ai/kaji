//go:build darwin && !ios

package remotedesktop

import (
	"errors"
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var macLock struct {
	once    sync.Once
	ok      bool
	session func() uintptr
	release func(cf uintptr)
	lock    func() int32
}

// loadLock finds the window server's description of the login session and what Control-Command-Q calls, which only the login framework has.
func loadLock() bool {
	macLock.once.Do(func() {
		open := func(path string) uintptr {
			lib, err := purego.Dlopen(path, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
			if err != nil {
				return 0
			}
			return lib
		}
		graphics := open("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
		foundation := open("/System/Library/Frameworks/Foundation.framework/Foundation")
		login := open("/System/Library/PrivateFrameworks/login.framework/Versions/Current/login")
		if graphics == 0 || foundation == 0 || login == 0 {
			return
		}
		lock, err := purego.Dlsym(login, "SACLockScreenImmediate")
		if err != nil {
			return
		}
		purego.RegisterFunc(&macLock.lock, lock)
		purego.RegisterLibFunc(&macLock.session, graphics, "CGSessionCopyCurrentDictionary")
		purego.RegisterLibFunc(&macLock.release, foundation, "CFRelease")
		macLock.ok = true
	})
	return macLock.ok
}

// Locked implements Locker. The session of a user who switched to another one counts as locked: the screen is not theirs.
func (*macBackend) Locked() bool {
	if !loadLock() {
		return true
	}
	dict := macLock.session()
	if dict == 0 {
		return true
	}
	defer macLock.release(dict)
	locked := false
	pooled(func() {
		is := func(name string) bool {
			key := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), name)
			value := objc.ID(dict).Send(objc.RegisterName("objectForKey:"), key)
			return value != 0 && objc.Send[bool](value, objc.RegisterName("boolValue"))
		}
		locked = is("CGSSessionScreenIsLocked") || !is("kCGSSessionOnConsoleKey")
	})
	return locked
}

// Lock implements Locker.
func (*macBackend) Lock() error {
	if !loadLock() {
		return errors.New("this version of macOS does not say how to lock its screen")
	}
	if code := macLock.lock(); code != 0 {
		return fmt.Errorf("macOS did not lock its screen (%d)", code)
	}
	return nil
}
