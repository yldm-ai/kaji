//go:build (darwin && !ios) || (linux && !android)

package state

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A disk that takes its time does not hold up the interface, which goes on noting what is to be written.
func TestASlowDiskDoesNotHoldUpTheInterface(t *testing.T) {
	d, owner := startPairingDaemon(t)
	_, ag := startTalk(t, owner)
	told(t, owner, ag, "Rename the parser")
	s, app := readOnce(t, t.TempDir(), HostEntry{ID: "far", Name: "Studio", URL: d.WSURL()}, ag, "Rename the parser")
	if len(s.Projects.GetUntracked()) == 0 {
		t.Fatal("a write would look for the projects in the pipe")
	}
	within := func(limit time.Duration, cond func() bool) bool {
		for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if cond() {
				return true
			}
		}
		return false
	}
	// write has the interface write a list that changed. The clock stands still, so the app writes nothing by itself.
	write := func(title string) {
		app.Post(func() {
			list := slices.Clone(s.Sessions.GetUntracked())
			list[0].Title = title
			s.Sessions.Set(list)
			s.PhoneCopy.write()
		})
		app.Settle()
	}

	// This waits for the write that readOnce saw, which deletes files that it does not know at its end.
	s.PhoneCopy.trim()
	list := filepath.Join(s.PhoneCopy.hostDir("far"), "list.json")
	// Open, the old list keeps its identity, which a new file could take over otherwise.
	held, err := os.Open(list)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	old, err := held.Stat()
	if err != nil {
		t.Fatal(err)
	}
	// Opening a pipe to write takes until somebody opens it to read.
	pipe := list + ".new"
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() {
		fd, err := syscall.Open(pipe, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Errorf("open the pipe: %v", err)
			return
		}
		defer syscall.Close(fd)
		buf, got := make([]byte, 64<<10), 0
		if !within(5*time.Second, func() bool {
			n, err := syscall.Read(fd, buf)
			got += max(n, 0)
			return n == 0 && err == nil && got > 0
		}) {
			t.Errorf("the write did not end, %d bytes came", got)
		}
	})

	write("first")
	if !within(5*time.Second, func() bool {
		stacks := make([]byte, 4<<20)
		return bytes.Contains(stacks[:runtime.Stack(stacks, true)], []byte("(*PhoneCopyState).put"))
	}) {
		t.Fatal("no write began")
	}
	timer := time.AfterFunc(3*time.Second, release)
	began := time.Now()
	write("second")
	took := time.Since(began)
	timer.Stop()
	release()
	if took > time.Second {
		t.Fatalf("the interface waited %v for the disk", took)
	}
	// The first write leaves the pipe in the place of the list and the second one a file.
	if !within(5*time.Second, func() bool {
		now, err := os.Lstat(list)
		return err == nil && now.Mode().IsRegular() && !os.SameFile(old, now)
	}) {
		t.Fatal("the second write did not come")
	}
	if l, ok := s.PhoneCopy.readList("far"); !ok || len(l.Sessions) != 1 || l.Sessions[0].Title != "second" {
		t.Fatalf("kept %+v", l.Sessions)
	}
}
