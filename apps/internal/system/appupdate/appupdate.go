//go:build !js && !ios && !android

// Package appupdate brings the app of a Mac back when an update of it does not start. NSGo checks, downloads and swaps in the update; what it replaced is gone then. This package keeps a copy of the running version, watches from that copy whether the new one comes up, and puts the old one back when it does not.
//
// The parts of an update meet in files: the old app writes a Pending before it restarts, the new one notes its start in it and removes it once it works (Confirm), and the watcher, which runs from the copy, waits for that.
package appupdate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"

	jsonv2 "github.com/go-json-experiment/json"
)

// watchFlag starts the program as the watcher of an update instead of the app. The folder of the records follows it.
const watchFlag = "--kaji-watch-update"

const (
	// startTimeout is how long the new version may take from the end of the old one until it works. It covers the swap, for which the whole app's signature is checked, and the first start, for which macOS checks it again.
	startTimeout = 3 * time.Minute
	// exitTimeout is how long the old version may take to quit. NSGo gives the swap up after a minute.
	exitTimeout = 90 * time.Second
	// maxStarts is how many starts a version gets that nobody watches, as after a quit: when it never worked, the next start brings the old one back.
	maxStarts = 2
)

// Pending is an update on its way.
type Pending struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Bundle is the folder of the app, such as /Applications/Kaji.app.
	Bundle string `json:"bundle"`
	// Starts counts the starts of To, and PID is the process of the last one.
	Starts int `json:"starts,omitempty"`
	PID    int `json:"pid,omitempty"`
}

// Outcome is how the last update ended.
type Outcome struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Failed says why From runs again, and is empty after an update that worked.
	Failed string    `json:"failed,omitempty"`
	At     time.Time `json:"at"`
	// Seen is set once the user was told.
	Seen bool `json:"seen,omitempty"`
}

// Store is the folder with the records of one app and the copy of its old version.
type Store struct{ Dir string }

// Open returns the store of the app with the bundle identifier id in the Kaji home, "" for the usual one. Each client has its own, as they update apart from each other.
func Open(home, id string) (Store, error) {
	dir, err := config.ResolveHomeDir(home)
	if err != nil {
		return Store{}, err
	}
	if id == "" || id != filepath.Base(id) {
		return Store{}, fmt.Errorf("%q does not identify an app", id)
	}
	return Store{Dir: filepath.Join(dir, "app-updates", id)}, nil
}

func (s Store) pendingPath() string { return filepath.Join(s.Dir, "pending.json") }
func (s Store) outcomePath() string { return filepath.Join(s.Dir, "last.json") }

// previous is the copy of the old version. Its name does not end in .app, so that macOS never offers it as a second Kaji.
func (s Store) previous() string { return filepath.Join(s.Dir, "previous") }

func read[T any](path string) (v T, ok bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return v, false, nil
	}
	if err == nil {
		err = jsonv2.Unmarshal(data, &v)
	}
	if err != nil {
		return v, false, fmt.Errorf("%s: %w", path, err)
	}
	return v, true, nil
}

// Pending returns the update on its way, if there is one.
func (s Store) Pending() (Pending, bool, error) { return read[Pending](s.pendingPath()) }

// Last returns how the last update ended, if there was one.
func (s Store) Last() (Outcome, bool) {
	o, ok, _ := read[Outcome](s.outcomePath())
	return o, ok
}

// Failed reports whether version was installed and did not work. It is not installed again by itself.
func (s Store) Failed(version string) bool {
	o, ok := s.Last()
	return ok && o.Failed != "" && o.To == version
}

// Tell returns the outcome that the user was not told about yet, and notes that they are now.
func (s Store) Tell() (Outcome, bool) {
	o, ok := s.Last()
	if !ok || o.Seen {
		return Outcome{}, false
	}
	o.Seen = true
	return o, devrelease.WriteJSON(s.outcomePath(), o) == nil
}

// BundleOf returns the folder of the app that exe is the program of, or "" for a program outside one.
func BundleOf(exe string) string {
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	bundle := filepath.Dir(contents)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" || filepath.Ext(bundle) != ".app" {
		return ""
	}
	return bundle
}

// Prepare keeps a copy of bundle, which runs version from, before version to takes its place.
func (s Store) Prepare(bundle, from, to string) error {
	if p, ok, _ := s.Pending(); ok && p.From == from && p.Bundle == bundle {
		if _, err := os.Stat(filepath.Join(s.previous(), "Contents")); err == nil {
			// The copy is of the running version already.
			p.To, p.Starts, p.PID = to, 0, 0
			return devrelease.WriteJSON(s.pendingPath(), p)
		}
	}
	if err := s.Abandon(); err != nil {
		return err
	}
	if err := os.MkdirAll(s.previous(), 0o700); err != nil {
		return err
	}
	if err := copyTree(filepath.Join(bundle, "Contents"), filepath.Join(s.previous(), "Contents")); err != nil {
		_ = os.RemoveAll(s.previous())
		return fmt.Errorf("keep the running version: %w", err)
	}
	return devrelease.WriteJSON(s.pendingPath(), Pending{From: from, To: to, Bundle: bundle})
}

// Started notes that version starts. It returns true when the version never worked in earlier starts: the old one takes its place then, and this process has to end.
func (s Store) Started(version string) (end bool) {
	p, ok, err := s.Pending()
	if err != nil || !ok || p.To != version {
		return false
	}
	over := p.Starts >= maxStarts
	p.Starts, p.PID = p.Starts+1, os.Getpid()
	err = devrelease.WriteJSON(s.pendingPath(), p)
	return over && err == nil && s.Watch(p.PID) == nil
}

// Confirm notes that version works, which ends the watch. Without an update to it on its way it does nothing.
func (s Store) Confirm(version string) error {
	p, ok, err := s.Pending()
	if err != nil || !ok || p.To != version {
		return err
	}
	return s.finish(Outcome{From: p.From, To: p.To})
}

// Abandon forgets an update that is not going to be installed.
func (s Store) Abandon() error {
	return errors.Join(os.RemoveAll(s.pendingPath()), os.RemoveAll(s.previous()))
}

// finish records how the update ended and removes what it needed. The watcher takes a missing Pending as the end, so that goes after the outcome is there.
func (s Store) finish(o Outcome) error {
	o.At = time.Now().UTC()
	return errors.Join(devrelease.WriteJSON(s.outcomePath(), o), s.Abandon())
}

// Watch starts the watcher for the update on its way, before the app with the process pid restarts.
func (s Store) Watch(pid int) error {
	if _, ok, err := s.Pending(); err != nil {
		return err
	} else if !ok {
		return errors.New("no update is on its way")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return startDetached(filepath.Join(s.previous(), "Contents", "MacOS", filepath.Base(exe)), watchFlag, s.Dir, fmt.Sprint(pid))
}

// RunWatcher runs the watcher when args ask for it, and reports whether they did. main calls it before anything else.
func RunWatcher(args []string) bool {
	if len(args) != 3 || args[0] != watchFlag {
		return false
	}
	var pid int
	if _, err := fmt.Sscan(args[2], &pid); err != nil || pid <= 0 {
		return true
	}
	exe, err := os.Executable()
	if err != nil {
		return true
	}
	s := Store{Dir: args[1]}
	// It only ever puts back the copy that it runs from, so whoever starts it cannot have it install something else.
	if own, err := filepath.EvalSymlinks(filepath.Join(s.previous(), "Contents", "MacOS")); err != nil || own != realDir(exe) {
		return true
	}
	w := watcher{store: s, exe: filepath.Base(exe), poll: 500 * time.Millisecond, exit: exitTimeout, start: startTimeout, system: system{}}
	if err := w.run(pid); err != nil {
		fmt.Fprintln(os.Stderr, "kaji:", err)
	}
	return true
}

func realDir(exe string) string {
	dir, err := filepath.EvalSymlinks(filepath.Dir(exe))
	if err != nil {
		return filepath.Dir(exe)
	}
	return dir
}

// computer is what the watcher asks of the system.
type computer interface {
	alive(pid int) bool
	// verify checks that the copy at contents is complete and is the app of bundle.
	verify(contents, bundle string) error
	// end ends the processes of the program at exe.
	end(exe string)
	open(bundle string) error
}

type watcher struct {
	store             Store
	exe               string
	poll, exit, start time.Duration
	system            computer
}

// run waits for the app with the process pid to quit and for the new version to work, and puts the old one back when it does not.
func (w watcher) run(pid int) error {
	for waited := time.Duration(0); w.system.alive(pid); waited += w.poll {
		if waited >= w.exit {
			// A quit that somebody took back. The update is installed when the app quits the next time.
			return nil
		}
		time.Sleep(w.poll)
	}
	// Counted in steps, so that the sleep of a closed laptop is no time that the app had.
	for waited := time.Duration(0); ; waited += w.poll {
		p, ok, err := w.store.Pending()
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		switch {
		case p.Starts > maxStarts && p.PID == pid:
			// The start that asked for this watcher.
			return w.restore(p, "it did not start several times")
		case p.Starts > 0 && !w.system.alive(p.PID):
			// It may have confirmed and quit since it was read.
			if _, ok, err := w.store.Pending(); err == nil && !ok {
				return nil
			}
			return w.restore(p, "it ended while it started")
		case waited >= w.start && p.Starts > 0:
			return w.restore(p, "it did not become ready")
		case waited >= w.start:
			if w.same(p.Bundle) {
				// The swap did not happen, so nothing has to go back.
				err := w.store.finish(Outcome{From: p.From, To: p.To, Failed: "it could not be installed"})
				return errors.Join(err, w.system.open(p.Bundle))
			}
			return w.restore(p, "it did not start")
		}
		time.Sleep(w.poll)
	}
}

// same reports whether the bundle still has the program of the old version.
func (w watcher) same(bundle string) bool {
	program := filepath.Join("Contents", "MacOS", w.exe)
	now, err := devrelease.Digest(filepath.Join(bundle, program))
	if err != nil {
		return false
	}
	kept, err := devrelease.Digest(filepath.Join(w.store.previous(), program))
	return err == nil && now == kept
}

// restore puts the old version back into the bundle and opens it.
func (w watcher) restore(p Pending, why string) error {
	kept := filepath.Join(w.store.previous(), "Contents")
	if err := w.system.verify(kept, p.Bundle); err != nil {
		return fmt.Errorf("%s: the kept version cannot go back: %w", why, err)
	}
	// Beside the app, so that the rest is renames on one disk.
	stage, err := os.MkdirTemp(filepath.Dir(p.Bundle), "."+strings.TrimSuffix(filepath.Base(p.Bundle), ".app")+"-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	next, old, now := filepath.Join(stage, "Contents"), filepath.Join(stage, "Failed"), filepath.Join(p.Bundle, "Contents")
	if err := copyTree(kept, next); err != nil {
		return err
	}
	// Only the app itself: the daemon runs from this folder too, with the sessions.
	w.system.end(filepath.Join(now, "MacOS", w.exe))
	if err := os.Rename(now, old); err != nil {
		return err
	}
	if err := os.Rename(next, now); err != nil {
		return errors.Join(err, os.Rename(old, now))
	}
	return errors.Join(w.store.finish(Outcome{From: p.From, To: p.To, Failed: why}), w.system.open(p.Bundle))
}

// App updates the running app. Its version and folder do not change while it runs.
type App struct {
	Store
	Version, Bundle string
}

// Running returns the updates of the running app with the bundle identifier id, or nil when nothing can bring it back, as outside macOS.
func Running(home, id, version string) *App {
	exe, err := os.Executable()
	if err != nil || !Supported || BundleOf(exe) == "" {
		return nil
	}
	s, err := Open(home, id)
	if err != nil {
		return nil
	}
	return &App{Store: s, Version: version, Bundle: BundleOf(exe)}
}

func (a *App) Prepare(to string) error { return a.Store.Prepare(a.Bundle, a.Version, to) }
func (a *App) Watch() error            { return a.Store.Watch(os.Getpid()) }
func (a *App) Confirm() error          { return a.Store.Confirm(a.Version) }

// Tell returns what the user was not told yet about the last update. failed is why from runs again, or empty.
func (a *App) Tell() (from, to, failed string, ok bool) {
	o, ok := a.Store.Tell()
	return o.From, o.To, o.Failed, ok
}
