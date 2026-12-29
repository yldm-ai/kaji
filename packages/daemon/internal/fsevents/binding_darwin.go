package fsevents

import (
	"errors"
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// FSEvents.h
const (
	sinceNow = ^uint64(0)

	// kFSEventStreamCreateFlagWatchRoot is left out: it holds every folder on the way to a watched one open.
	createNoDefer    = 0x02 // the first event after a quiet spell comes at once
	createFileEvents = 0x10 // names the file and not only its folder

	flagMustScanSubDirs = 0x01
	flagCreated         = 0x100
	flagRemoved         = 0x200
	flagInodeMeta       = 0x400
	flagRenamed         = 0x800
	flagModified        = 0x1000
	flagFinderInfo      = 0x2000
	flagChangeOwner     = 0x4000
	flagXattr           = 0x8000

	utf8Encoding = 0x08000100
	// latency is how many seconds events are gathered after the first one, which comes at once.
	latency = 0.05
)

type streamContext struct {
	version, info, retain, release, describe uintptr
}

var system struct {
	create        func(alloc, callback uintptr, ctx *streamContext, paths uintptr, since uint64, latency float64, flags uint32) uintptr
	setQueue      func(stream, queue uintptr)
	start         func(stream uintptr) bool
	stop          func(stream uintptr)
	invalidate    func(stream uintptr)
	releaseStream func(stream uintptr)
	newString     func(alloc uintptr, s string, encoding uint32) uintptr
	newArray      func(alloc uintptr, values *uintptr, n int, callbacks uintptr) uintptr
	release       func(ref uintptr)
	arrayRetains  uintptr
	queue         uintptr
	callback      uintptr

	mu       sync.Mutex
	watchers map[uintptr]*Watcher
	lastID   uintptr
}

// load binds the few functions of the system libraries through purego, so the daemon is still built without cgo.
var load = sync.OnceValue(func() error {
	services, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	foundation, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	libSystem, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	var newQueue func(label string, attr uintptr) uintptr
	for _, f := range []struct {
		lib  uintptr
		name string
		fn   any
	}{
		{services, "FSEventStreamCreate", &system.create},
		{services, "FSEventStreamSetDispatchQueue", &system.setQueue},
		{services, "FSEventStreamStart", &system.start},
		{services, "FSEventStreamStop", &system.stop},
		{services, "FSEventStreamInvalidate", &system.invalidate},
		{services, "FSEventStreamRelease", &system.releaseStream},
		{foundation, "CFStringCreateWithCString", &system.newString},
		{foundation, "CFArrayCreate", &system.newArray},
		{foundation, "CFRelease", &system.release},
		{libSystem, "dispatch_queue_create", &newQueue},
	} {
		sym, err := purego.Dlsym(f.lib, f.name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(f.fn, sym)
	}
	if system.arrayRetains, err = purego.Dlsym(foundation, "kCFTypeArrayCallBacks"); err != nil {
		return err
	}
	if system.queue = newQueue("dev.yldm.kaji.fsevents", 0); system.queue == 0 {
		return errors.New("no dispatch queue")
	}
	// One callback serves every stream: purego never frees one.
	system.callback = purego.NewCallback(received)
	system.watchers = make(map[uintptr]*Watcher)
	return nil
})

// received runs on a thread of the dispatch queue.
func received(_, id uintptr, n uintptr, paths, flags, _ unsafe.Pointer) {
	system.mu.Lock()
	w := system.watchers[id]
	system.mu.Unlock()
	if w == nil || n == 0 {
		return
	}
	w.receive(unsafe.Slice((**byte)(paths), n), unsafe.Slice((*uint32)(flags), n))
}

// startStream makes a stream that tells the watcher id of everything below folder.
func startStream(id uintptr, folder string) (uintptr, error) {
	path := system.newString(0, folder, utf8Encoding)
	if path == 0 {
		return 0, fmt.Errorf("fsevents: %q is not a path", folder)
	}
	defer system.release(path)
	list := system.newArray(0, &path, 1, system.arrayRetains)
	if list == 0 {
		return 0, errors.New("fsevents: no list of paths")
	}
	defer system.release(list)
	stream := system.create(0, system.callback, &streamContext{info: id}, list, sinceNow, latency, createNoDefer|createFileEvents)
	if stream == 0 {
		return 0, errors.New("fsevents: no stream")
	}
	system.setQueue(stream, system.queue)
	if !system.start(stream) {
		system.invalidate(stream)
		system.releaseStream(stream)
		return 0, errors.New("fsevents: the stream did not start")
	}
	return stream, nil
}

func endStream(stream uintptr) {
	system.stop(stream)
	system.invalidate(stream)
	system.releaseStream(stream)
}

// realPath is the path under which the system reports events of dir: without links, and spelled as on the disk.
func realPath(dir string) (string, error) {
	const eventOnly = 0x8000 // O_EVTONLY: does not keep a volume from being ejected
	fd, err := syscall.Open(dir, eventOnly|syscall.O_CLOEXEC|syscall.O_DIRECTORY, 0)
	if err != nil {
		return "", &syscallError{dir, err}
	}
	defer syscall.Close(fd)
	var buf [1024]byte // MAXPATHLEN
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return "", &syscallError{dir, errno}
	}
	return text(&buf[0]), nil
}

type syscallError struct {
	dir string
	err error
}

func (e *syscallError) Error() string { return "fsevents: " + e.dir + ": " + e.err.Error() }
func (e *syscallError) Unwrap() error { return e.err }

// text copies the C string at p.
func text(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}
