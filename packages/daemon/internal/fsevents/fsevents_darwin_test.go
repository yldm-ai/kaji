package fsevents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

func watch(t *testing.T, dirs ...string) *Watcher {
	t.Helper()
	if !Prompt() {
		t.Skip("FSEvents answers late on this computer")
	}
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	for _, dir := range dirs {
		if err := w.Add(dir); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// next waits for an event of name with one of ops. Other events are let through: the system reports what happened shortly before the watch too.
func next(t *testing.T, w *Watcher, name string, ops fsnotify.Op) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev := <-w.Events:
			if ev.Name == name && ev.Op&ops != 0 {
				return
			}
		case <-deadline:
			t.Fatalf("no %s of %s", ops, name)
		}
	}
}

func write(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(path), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReportsWhatHappensInAFolder(t *testing.T) {
	dir := t.TempDir()
	w := watch(t, dir)
	file, moved := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	write(t, file)
	next(t, w, file, fsnotify.Create)
	write(t, file)
	next(t, w, file, fsnotify.Write)
	if err := os.Rename(file, moved); err != nil {
		t.Fatal(err)
	}
	next(t, w, file, fsnotify.Remove)
	next(t, w, moved, fsnotify.Create)
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	next(t, w, moved, fsnotify.Remove)
}

// Only the folders that were added are reported, although the stream sees everything below the topmost one.
func TestLeavesOutFoldersThatWereNotAdded(t *testing.T) {
	dir := t.TempDir()
	ignored := mkdir(t, filepath.Join(dir, "ignored"))
	kept := mkdir(t, filepath.Join(dir, "kept"))
	w := watch(t, dir, kept)
	write(t, filepath.Join(ignored, "file"))
	last := filepath.Join(kept, "file")
	write(t, last)
	for deadline := time.After(10 * time.Second); ; {
		select {
		case ev := <-w.Events:
			if filepath.Dir(ev.Name) == ignored {
				t.Fatalf("reported %s", ev)
			}
			if ev.Name == last {
				return
			}
		case <-deadline:
			t.Fatal("the file in the other folder was not reported")
		}
	}
}

// A folder that was opened through a link is reported under that name, also when another one was added by its real path.
func TestReportsUnderTheNamesOfTheFolder(t *testing.T) {
	base := t.TempDir()
	dir, link := mkdir(t, filepath.Join(base, "dir")), filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	w := watch(t, link, dir)
	write(t, filepath.Join(dir, "file"))
	want := []string{filepath.Join(link, "file"), filepath.Join(dir, "file")}
	for deadline := time.After(10 * time.Second); len(want) > 0; {
		select {
		case ev := <-w.Events:
			want = slices.DeleteFunc(want, func(name string) bool { return name == ev.Name })
		case <-deadline:
			t.Fatalf("not reported: %q", want)
		}
	}
}

func TestReportsAFolderThatIsBack(t *testing.T) {
	base := t.TempDir()
	dir := mkdir(t, filepath.Join(base, "above", "dir"))
	w := watch(t, dir)
	for range 2 {
		if err := os.RemoveAll(filepath.Join(base, "above")); err != nil {
			t.Fatal(err)
		}
		next(t, w, dir, fsnotify.Remove)
		if err := w.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := w.Add(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a missing folder: %v", err)
		}
		mkdir(t, dir)
		if err := w.Add(dir); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "file")
		write(t, file)
		next(t, w, file, fsnotify.Create)
	}
}

// Nothing is lost while other folders are added, and no file is held open.
func TestKeepsReportingWhileFoldersAreAdded(t *testing.T) {
	const count = 60
	base := t.TempDir()
	first := mkdir(t, filepath.Join(base, "first"))
	w := watch(t, first)
	open := openFiles()
	missing := make(map[string]bool)
	var files []string
	for i := range count {
		file := filepath.Join(first, fmt.Sprintf("file-%d", i))
		files, missing[file] = append(files, file), true
	}
	var wg sync.WaitGroup
	for i := range count {
		dir := mkdir(t, filepath.Join(base, fmt.Sprintf("dir-%d", i)))
		for j := range 5 {
			write(t, filepath.Join(dir, fmt.Sprint(j)))
		}
		wg.Go(func() {
			if err := w.Add(dir); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Go(func() {
		for _, file := range files {
			if err := os.WriteFile(file, nil, 0o644); err != nil {
				t.Error(err)
			}
			time.Sleep(3 * time.Millisecond)
		}
	})
	for deadline := time.After(20 * time.Second); len(missing) > 0; {
		select {
		case ev := <-w.Events:
			delete(missing, ev.Name)
		case <-deadline:
			t.Fatalf("%d of %d files were not reported", len(missing), count)
		}
	}
	wg.Wait()
	if more := openFiles() - open; more > 5 {
		t.Errorf("%d more files are open", more)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.streams) != count+1 {
		t.Errorf("there are %d streams", len(w.streams))
	}
}

func openFiles() int {
	list, _ := os.ReadDir("/dev/fd")
	return len(list)
}

func TestLostEventsNameTheFoldersToLookThrough(t *testing.T) {
	base := t.TempDir()
	one, two := mkdir(t, filepath.Join(base, "one")), mkdir(t, filepath.Join(base, "two"))
	in, out := mkdir(t, filepath.Join(one, "in")), mkdir(t, filepath.Join(one, "out"))
	w := watch(t, one, in, two)
	lost := func(dir string) []string {
		real, err := realPath(dir)
		if err != nil {
			t.Fatal(err)
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		w.queued, w.flags = nil, make(map[string]uint32)
		w.lostLocked(real)
		return w.queued
	}
	if got := lost(base); len(got) != 2 {
		t.Errorf("above both: %q", got)
	}
	if got := lost(in); len(got) != 1 || filepath.Base(got[0]) != "in" {
		t.Errorf("in a watched folder: %q", got)
	}
	if got := lost(out); len(got) != 0 {
		t.Errorf("in a folder that is not watched: %q", got)
	}
}

func TestCloseEndsTheEvents(t *testing.T) {
	dir := t.TempDir()
	w := watch(t, dir)
	write(t, filepath.Join(dir, "file"))
	if err := errors.Join(w.Close(), w.Close()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.After(10 * time.Second); ; {
		select {
		case _, ok := <-w.Events:
			if ok {
				continue
			}
		case <-deadline:
			t.Fatal("the events did not end")
		}
		break
	}
	if err := w.Add(dir); !errors.Is(err, fsnotify.ErrClosed) {
		t.Fatalf("adding to a closed watcher: %v", err)
	}
}

// A tree has one stream, which ends with the last of its folders.
func TestOneStreamForATree(t *testing.T) {
	dir := t.TempDir()
	in := mkdir(t, filepath.Join(dir, "in"))
	w := watch(t, dir, in)
	streams := func() int {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.streams)
	}
	if n := streams(); n != 1 {
		t.Fatalf("a tree has %d streams", n)
	}
	if err := w.Remove(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(in, "file")
	write(t, file)
	next(t, w, file, fsnotify.Create)
	if err := w.Remove(in); err != nil {
		t.Fatal(err)
	}
	if n := streams(); n != 0 {
		t.Fatalf("%d streams are left", n)
	}
	if err := w.Remove(in); !errors.Is(err, fsnotify.ErrNonExistentWatch) {
		t.Fatalf("removed twice: %v", err)
	}
}

// The daemon replaces its program while it watches folders. syscall.Exec waits for the signals that preempt a thread, so a callback on a thread that takes none kept it from ever getting there.
func TestTheProgramCanBeReplacedWhileFoldersAreWatched(t *testing.T) {
	const env = "KAJI_FSEVENTS_TEST_EXEC"
	switch os.Getenv(env) {
	case "watch":
		w, err := New()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for range w.Events {
			}
		}()
		var dirs []string
		for range 40 {
			dirs = append(dirs, t.TempDir())
			if err := w.Add(dirs[len(dirs)-1]); err != nil {
				t.Fatal(err)
			}
		}
		for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
			for _, dir := range dirs {
				_ = os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o600)
			}
		}
		_ = os.Setenv(env, "replaced")
		t.Fatal(syscall.Exec(os.Args[0], os.Args, os.Environ()))
	case "replaced":
		fmt.Println("the new program runs")
		return
	}
	for range 5 {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), env+"=watch")
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil || !strings.Contains(string(out), "the new program runs") {
			t.Fatalf("the program was not replaced: %v\n%s", err, out)
		}
	}
}
