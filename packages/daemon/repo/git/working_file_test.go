//go:build !js

package git

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWorkingFilesAreReadInTheCheckout reads files that git listed after their folder, or the file itself, gave way to a link.
func TestWorkingFilesAreReadInTheCheckout(t *testing.T) {
	const other = "text of another folder"
	top, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "notes.txt"), other)
	writeFile(t, filepath.Join(top, "kept", "notes.txt"), "own text")
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(top, name)); err != nil {
			t.Skipf("symbolic links are unavailable: %v", err)
		}
	}
	link(outside, "moved")
	link(filepath.Join(outside, "notes.txt"), "link.txt")
	link("kept", "inside")
	s := &Service{}
	if raw, err := s.readUntracked(top, filepath.Join("moved", "notes.txt")); err == nil {
		t.Errorf("a file behind a folder that leads out = %q", raw)
	}
	if raw, err := s.readUntracked(top, "link.txt"); err != nil || string(raw) != filepath.ToSlash(filepath.Join(outside, "notes.txt")) {
		t.Errorf("a link = %q, %v", raw, err)
	}
	if raw, err := s.readUntracked(top, filepath.Join("inside", "notes.txt")); err != nil || string(raw) != "own text" {
		t.Errorf("a file behind a folder of the checkout = %q, %v", raw, err)
	}

	name := filepath.Join(top, "changing.txt")
	writeFile(t, name, "own text")
	stop := make(chan struct{})
	var swapping sync.WaitGroup
	swapping.Go(func() {
		tmp := filepath.Join(top, "changing.tmp")
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := os.Symlink(filepath.Join(outside, "notes.txt"), tmp); err != nil {
				t.Error(err)
				return
			}
			_ = os.Rename(tmp, name)
			_ = os.WriteFile(tmp, []byte("own text"), 0o644)
			_ = os.Rename(tmp, name)
		}
	})
	defer swapping.Wait()
	defer close(stop)
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		if raw, err := s.readUntracked(top, "changing.txt"); err == nil && string(raw) == other {
			t.Fatal("a file that gave way to a link is read behind the link")
		}
	}
}

// TestPackedFilesAreReadInTheCheckout packs a file that gave way to a link after it was listed.
func TestPackedFilesAreReadInTheCheckout(t *testing.T) {
	const other = "text of another folder"
	top, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "notes.txt"), other)
	name := filepath.Join(top, "notes.txt")
	writeFile(t, name, strings.Repeat("x", len(other)))
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "notes.txt"), name); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	packed := filepath.Join(t.TempDir(), "untracked.tar")
	_, err = writeUntrackedTar(packed, top, []untrackedEntry{{path: "notes.txt", info: info}})
	raw, _ := os.ReadFile(packed)
	if err == nil || bytes.Contains(raw, []byte(other)) {
		t.Errorf("packed %d bytes with the text of another folder: %t, error %v", len(raw), bytes.Contains(raw, []byte(other)), err)
	}
}
