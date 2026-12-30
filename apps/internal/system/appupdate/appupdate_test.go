//go:build !js && !ios && !android && !windows

package appupdate

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const program = "kaji"

// app writes an app of version as a folder, with the command that the daemon runs from beside its program.
func app(t *testing.T, bundle, version string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(bundle, "Contents")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(bundle, "Contents", "MacOS")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{program, "kaji-cli"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+" "+version), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func installed(t *testing.T, bundle string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(bundle, "Contents", "MacOS", program))
	if err != nil {
		t.Fatal(err)
	}
	return string(data[len(program)+1:])
}

// mac stands in for the computer. Each look at a process calls step, which plays the part of the app.
type mac struct {
	running map[int]bool
	step    func(look int)
	looks   int
	ended   []string
	opened  int
	broken  error
}

func (m *mac) alive(pid int) bool {
	m.looks++
	if m.step != nil {
		m.step(m.looks)
	}
	return m.running[pid]
}
func (m *mac) verify(string, string) error { return m.broken }
func (m *mac) end(exe string)              { m.ended = append(m.ended, exe) }
func (m *mac) open(string) error           { m.opened++; return nil }

const oldPID, newPID = 11, 22

// updating prepares an update from version 1 to 2 and returns what watches it.
func updating(t *testing.T) (watcher, *mac, string) {
	t.Helper()
	dir := t.TempDir()
	bundle := filepath.Join(dir, "Kaji.app")
	app(t, bundle, "1")
	s, err := Open(filepath.Join(dir, "home"), "dev.yldm.kaji")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Prepare(bundle, "1", "2"); err != nil {
		t.Fatal(err)
	}
	m := &mac{running: map[int]bool{}}
	return watcher{store: s, exe: program, poll: time.Millisecond, exit: 50 * time.Millisecond, start: 50 * time.Millisecond, system: m}, m, bundle
}

// starts notes a start of version 2 as the process newPID.
func starts(t *testing.T, s Store) {
	t.Helper()
	if s.Started("2") {
		t.Fatal("the first start was sent back")
	}
	p, _, err := s.Pending()
	if err != nil {
		t.Fatal(err)
	}
	p.PID = newPID
	writePending(t, s, p)
}

func TestWatcherLeavesAVersionThatWorks(t *testing.T) {
	w, m, bundle := updating(t)
	m.running[oldPID] = true
	m.step = func(look int) {
		switch look {
		case 3:
			app(t, bundle, "2")
			delete(m.running, oldPID)
			m.running[newPID] = true
			starts(t, w.store)
		case 6:
			if err := w.store.Confirm("2"); err != nil {
				t.Error(err)
			}
		}
	}
	if err := w.run(oldPID); err != nil {
		t.Fatal(err)
	}
	if v := installed(t, bundle); v != "2" || m.opened != 0 || len(m.ended) != 0 {
		t.Errorf("version %s, opened %d times, ended %v", v, m.opened, m.ended)
	}
	if _, err := os.Stat(w.store.previous()); !errors.Is(err, os.ErrNotExist) {
		t.Error("the copy of the old version is still there")
	}
	if o, ok := w.store.Tell(); !ok || o.From != "1" || o.To != "2" || o.Failed != "" {
		t.Errorf("the user hears %+v, %t", o, ok)
	}
	if _, ok := w.store.Tell(); ok {
		t.Error("the user hears it twice")
	}
	if w.store.Failed("2") {
		t.Error("version 2 counts as one that failed")
	}
}

func TestWatcherBringsTheOldVersionBack(t *testing.T) {
	for name, after := range map[string]func(t *testing.T, w watcher, m *mac){
		"it crashes":      func(t *testing.T, w watcher, m *mac) { starts(t, w.store) },
		"it hangs":        func(t *testing.T, w watcher, m *mac) { starts(t, w.store); m.running[newPID] = true },
		"it never starts": func(t *testing.T, w watcher, m *mac) {},
	} {
		t.Run(name, func(t *testing.T) {
			w, m, bundle := updating(t)
			app(t, bundle, "2")
			after(t, w, m)
			if err := w.run(oldPID); err != nil {
				t.Fatal(err)
			}
			if v := installed(t, bundle); v != "1" || m.opened != 1 {
				t.Errorf("version %s, opened %d times", v, m.opened)
			}
			// The daemon runs kaji-cli of the same folder and has the sessions.
			if want := []string{filepath.Join(bundle, "Contents", "MacOS", program)}; !slices.Equal(m.ended, want) {
				t.Errorf("ended %v, want only %v", m.ended, want)
			}
			if !w.store.Failed("2") || w.store.Failed("3") {
				t.Error("only version 2 failed")
			}
			if _, ok, _ := w.store.Pending(); ok {
				t.Error("the update is still on its way")
			}
			left, err := filepath.Glob(filepath.Join(filepath.Dir(bundle), ".Kaji-restore-*"))
			if err != nil || len(left) != 0 {
				t.Errorf("left %v, %v", left, err)
			}
		})
	}
}

func TestWatcherLeavesTheAppAlone(t *testing.T) {
	t.Run("the quit was taken back", func(t *testing.T) {
		w, m, bundle := updating(t)
		m.running[oldPID] = true
		if err := w.run(oldPID); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := w.store.Pending(); !ok || installed(t, bundle) != "1" || m.opened != 0 || w.store.Failed("2") {
			t.Error("the update does not wait for the next quit")
		}
	})
	t.Run("the kept copy is damaged", func(t *testing.T) {
		w, m, bundle := updating(t)
		app(t, bundle, "2")
		m.broken = errors.New("a sealed resource is missing")
		if err := w.run(oldPID); !errors.Is(err, m.broken) {
			t.Fatalf("got %v", err)
		}
		if installed(t, bundle) != "2" || len(m.ended) != 0 {
			t.Error("a damaged copy took the app's place")
		}
	})
}

func TestWatcherOpensTheAppWhenTheSwapFailed(t *testing.T) {
	w, m, bundle := updating(t)
	if err := w.run(oldPID); err != nil {
		t.Fatal(err)
	}
	if installed(t, bundle) != "1" || m.opened != 1 || len(m.ended) != 0 || !w.store.Failed("2") {
		t.Errorf("version %s, opened %d times, ended %v", installed(t, bundle), m.opened, m.ended)
	}
}

func TestPrepareKeepsTheRunningVersionOnly(t *testing.T) {
	w, _, bundle := updating(t)
	s := w.store
	// A newer update came before the first was installed: the copy stays, whatever became of the bundle.
	starts(t, s)
	if err := s.Prepare(bundle, "1", "3"); err != nil {
		t.Fatal(err)
	}
	if p, ok, err := s.Pending(); !ok || err != nil || p != (Pending{From: "1", To: "3", Bundle: bundle}) {
		t.Errorf("%+v, %t, %v", p, ok, err)
	}
	// The app was updated by hand, so the copy is of a version that nobody runs.
	app(t, bundle, "4")
	if err := s.Prepare(bundle, "4", "5"); err != nil {
		t.Fatal(err)
	}
	if v := installed(t, s.previous()); v != "4" {
		t.Errorf("kept %s", v)
	}
	if s.Started("4") {
		t.Error("a start of the old version was sent back")
	}
	if err := s.Confirm("4"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Pending(); !ok {
		t.Error("the old version confirmed the new one")
	}
}

func writePending(t *testing.T, s Store, p Pending) {
	t.Helper()
	data := `{"from":"` + p.From + `","to":"` + p.To + `","bundle":"` + p.Bundle + `","starts":` + string(rune('0'+p.Starts)) + `,"pid":22}`
	if err := os.WriteFile(s.pendingPath(), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A version that was installed at a quit has no watcher. When it broke twice, its third start starts one.
func TestTheThirdStartOfABrokenVersionBringsTheOldOneBack(t *testing.T) {
	w, _, bundle := updating(t)
	// Stands in for the kept program, which would run as the watcher.
	asked := filepath.Join(t.TempDir(), "asked")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.store.previous(), "Contents", "MacOS", filepath.Base(exe)), []byte("#!/bin/sh\necho \"$@\" > "+asked+".part && mv "+asked+".part "+asked+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	app(t, bundle, "2")
	for range maxStarts {
		if w.store.Started("2") {
			t.Fatal("sent back too early")
		}
	}
	if !w.store.Started("2") {
		t.Fatal("the third start went on")
	}
	for range 100 {
		if _, err := os.Stat(asked); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(asked); err != nil {
		t.Fatal("no watcher was started")
	}
	if err := w.run(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if v := installed(t, bundle); v != "1" || !w.store.Failed("2") {
		t.Errorf("version %s runs", v)
	}
}

func TestRunWatcherServesOnlyItsOwnCopy(t *testing.T) {
	if RunWatcher(nil) || RunWatcher([]string{"daemon", "status"}) {
		t.Error("other arguments were taken for the watcher's")
	}
	w, _, bundle := updating(t)
	app(t, bundle, "2")
	if !RunWatcher([]string{watchFlag, w.store.Dir, "999999"}) {
		t.Error("the watcher's arguments start the app")
	}
	if v := installed(t, bundle); v != "2" {
		t.Errorf("a program from elsewhere put version %s into the app", v)
	}
}

func TestBundleOf(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/Kaji.app/Contents/MacOS/kaji":   "/Applications/Kaji.app",
		"/usr/local/bin/kaji":                          "",
		"/home/me/app-updates/previous/Contents/MacOS": "",
	} {
		if got := BundleOf(exe); got != want {
			t.Errorf("%s is of %q, want %q", exe, got, want)
		}
	}
}
