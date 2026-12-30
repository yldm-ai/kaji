// Package fsevents watches folders with the FSEvents of macOS and reports like fsnotify, whose kqueue opens every file of a watched folder instead.
package fsevents

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// lookInterval is how often a watcher looks whether the topmost folders still exist: FSEvents tells of everything below them, and not that they are gone themselves.
const lookInterval = 2 * time.Second

// Watcher reports what changes directly in the folders that were added to it, under the names they were added by.
type Watcher struct {
	Events chan fsnotify.Event
	// Errors stays silent. Where the system lost events, the folders concerned are reported as created, so that whoever follows a tree walks it again.
	Errors chan error

	id   uintptr
	stop chan struct{}
	wake chan struct{}

	mu      sync.Mutex
	closed  bool
	folders map[string]*folder  // by the name it was added by
	names   map[string][]string // real path -> the names it was added by
	streams map[string]*stream  // by the real path of the folder it reports everything below of
	// queued holds what was reported and not passed on yet, in order. Events of one path that are waiting become one.
	queued []string
	flags  map[string]uint32
}

type folder struct {
	real string
	from *stream
}

// stream serves the topmost folder of a tree and every one added below it. It is never replaced by one with more folders, because events get lost in between.
type stream struct {
	root    string
	ref     uintptr
	folders int
	gone    bool          // root does not exist
	started chan struct{} // closed once ref or err is set
	err     error
}

// New returns a watcher of nothing yet.
func New() (*Watcher, error) { return newWatcher(os.Lstat) }

func newWatcher(lstat func(name string) (os.FileInfo, error)) (*Watcher, error) {
	if err := load(); err != nil {
		return nil, err
	}
	w := &Watcher{
		Events:  make(chan fsnotify.Event),
		Errors:  make(chan error),
		stop:    make(chan struct{}),
		wake:    make(chan struct{}, 1),
		folders: make(map[string]*folder),
		names:   make(map[string][]string),
		streams: make(map[string]*stream),
		flags:   make(map[string]uint32),
	}
	system.mu.Lock()
	system.lastID++
	w.id = system.lastID
	system.watchers[w.id] = w
	system.mu.Unlock()
	go w.pass()
	go w.lookOut(lstat)
	return w, nil
}

// Add watches dir, but not the folders in it. When it returns, changes in dir are reported.
func (w *Watcher) Add(dir string) error {
	dir = filepath.Clean(dir)
	real, err := realPath(dir)
	if err != nil {
		return err
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return fsnotify.ErrClosed
	}
	old := w.folders[dir]
	if old != nil && old.real == real {
		w.mu.Unlock()
		return nil
	}
	var unused *stream
	if old != nil {
		unused = w.dropLocked(dir)
	}
	s := w.streamOf(real)
	first := s == nil
	if first {
		s = &stream{root: real, started: make(chan struct{})}
		w.streams[real] = s
	}
	s.folders++
	w.folders[dir] = &folder{real: real, from: s}
	w.names[real] = append(w.names[real], dir)
	w.mu.Unlock()
	unused.end()
	if first {
		s.ref, s.err = startStream(w.id, real)
		close(s.started)
	}
	<-s.started
	if s.err != nil {
		_ = w.Remove(dir)
	}
	return s.err
}

// streamOf returns the stream that reports the real path, or nil.
func (w *Watcher) streamOf(real string) *stream {
	for {
		if s := w.streams[real]; s != nil {
			return s
		}
		up := filepath.Dir(real)
		if up == real {
			return nil
		}
		real = up
	}
}

// Remove ends the reports of dir.
func (w *Watcher) Remove(dir string) error {
	dir = filepath.Clean(dir)
	w.mu.Lock()
	if w.folders[dir] == nil {
		w.mu.Unlock()
		return fsnotify.ErrNonExistentWatch
	}
	unused := w.dropLocked(dir)
	w.mu.Unlock()
	unused.end()
	return nil
}

// dropLocked forgets a folder and returns its stream when it was the last one there. The caller ends it without the lock, which the events of a stream take.
func (w *Watcher) dropLocked(dir string) *stream {
	f := w.folders[dir]
	delete(w.folders, dir)
	names := slices.DeleteFunc(w.names[f.real], func(name string) bool { return name == dir })
	if len(names) == 0 {
		delete(w.names, f.real)
	} else {
		w.names[f.real] = names
	}
	if f.from.folders--; f.from.folders > 0 {
		return nil
	}
	if w.streams[f.from.root] == f.from {
		delete(w.streams, f.from.root)
	}
	return f.from
}

func (s *stream) end() {
	if s == nil {
		return
	}
	<-s.started
	if s.err == nil {
		endStream(s.ref)
	}
}

// Close ends the streams and closes Events and Errors.
func (w *Watcher) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	streams := w.streams
	w.streams, w.folders, w.names = nil, nil, nil
	w.mu.Unlock()
	close(w.stop)
	system.mu.Lock()
	delete(system.watchers, w.id)
	system.mu.Unlock()
	for _, s := range streams {
		s.end()
	}
	return nil
}

// receive queues what concerns a watched folder. It must not block the queue of the system.
func (w *Watcher) receive(paths []*byte, flags []uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	for i, p := range paths {
		path := text(p)
		if flags[i]&flagMustScanSubDirs != 0 {
			w.lostLocked(path)
		}
		if len(w.names[path]) == 0 && len(w.names[filepath.Dir(path)]) == 0 {
			continue
		}
		w.queueLocked(path, flags[i]&^flagMustScanSubDirs)
	}
	w.wakeUp()
}

func (w *Watcher) wakeUp() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// lookOut looks after the topmost folders apart from the events, as a network volume that does not answer holds up whoever asks for a folder on it.
func (w *Watcher) lookOut(lstat func(name string) (os.FileInfo, error)) {
	ticker := time.NewTicker(lookInterval)
	defer ticker.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-ticker.C:
			w.look(lstat)
		}
	}
}

// look reports the topmost folders that went away or came back since the last time.
func (w *Watcher) look(lstat func(name string) (os.FileInfo, error)) {
	w.mu.Lock()
	streams := slices.Collect(maps.Values(w.streams))
	w.mu.Unlock()
	for _, s := range streams {
		_, err := lstat(s.root)
		gone := errors.Is(err, os.ErrNotExist)
		w.mu.Lock()
		if s.gone != gone {
			s.gone = gone
			if len(w.names[s.root]) > 0 {
				w.queueLocked(s.root, flagRenamed)
				w.wakeUp()
			}
		}
		w.mu.Unlock()
	}
}

// lostLocked queues the watched folders to look through after events at or below path were lost.
func (w *Watcher) lostLocked(path string) {
	if len(w.names[path]) > 0 {
		w.queueLocked(path, flagCreated)
		return
	}
	for root := range w.streams {
		if len(w.names[root]) > 0 && below(root, path) {
			w.queueLocked(root, flagCreated)
		}
	}
}

func (w *Watcher) queueLocked(path string, flags uint32) {
	if _, ok := w.flags[path]; !ok {
		w.queued = append(w.queued, path)
	}
	w.flags[path] |= flags
}

// pass hands the queued events on.
func (w *Watcher) pass() {
	defer close(w.Errors)
	defer close(w.Events)
	for {
		select {
		case <-w.stop:
			return
		case <-w.wake:
		}
		w.mu.Lock()
		queued, flags := w.queued, w.flags
		w.queued, w.flags = nil, make(map[string]uint32)
		w.mu.Unlock()
		for _, path := range queued {
			op := operation(path, flags[path])
			w.mu.Lock()
			names := slices.Clone(w.names[path])
			base := filepath.Base(path)
			for _, dir := range w.names[filepath.Dir(path)] {
				if name := filepath.Join(dir, base); !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
			w.mu.Unlock()
			for _, name := range names {
				select {
				case w.Events <- fsnotify.Event{Name: name, Op: op}:
				case <-w.stop:
					return
				}
			}
		}
	}
}

// operation says what happened to path. The flags of a path add up over several changes, so only the disk knows whether it came or went last.
func operation(path string, flags uint32) fsnotify.Op {
	const (
		entry    = flagCreated | flagRemoved | flagRenamed
		metadata = flagInodeMeta | flagFinderInfo | flagChangeOwner | flagXattr
	)
	if flags&entry != 0 {
		if _, err := os.Lstat(path); err != nil {
			return fsnotify.Remove
		}
		if flags&flagModified != 0 {
			return fsnotify.Create | fsnotify.Write
		}
		return fsnotify.Create
	}
	if flags&flagModified == 0 && flags&metadata != 0 {
		return fsnotify.Chmod
	}
	return fsnotify.Write
}

// below reports whether path is folder or lies in it.
func below(path, folder string) bool {
	rest, ok := strings.CutPrefix(path, folder)
	return ok && (rest == "" || folder == "/" || rest[0] == '/')
}

const (
	promptTries = 5
	promptWait  = 300 * time.Millisecond
)

// Prompt is the first answer of Try in this process.
var Prompt = sync.OnceValue(Try)

// Try reports whether this computer delivers events at once now. The service behind FSEvents is shared by all programs, and where it is overloaded an event takes seconds.
func Try() bool {
	dir, err := os.MkdirTemp("", "kaji-fsevents-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	w, err := New()
	if err != nil {
		return false
	}
	defer w.Close()
	if err := w.Add(dir); err != nil {
		return false
	}
	for i := range promptTries {
		file := filepath.Join(dir, string(rune('a'+i)))
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			return false
		}
		deadline := time.After(promptWait)
		for arrived := false; !arrived; {
			select {
			case ev := <-w.Events:
				arrived = ev.Name == file
			case <-deadline:
				return false
			}
		}
	}
	return true
}
