package files

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestUploadsAndLinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	s, upload := NewService(), protocol.AttachmentUploadPath("a.png")
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			if runtime.GOOS == "windows" {
				t.Skip(err)
			}
			t.Fatal(err)
		}
	}
	refused := func(name string) {
		t.Helper()
		if err := s.WriteBytes(root, upload, []byte("x")); err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "is a link that leads out of") {
			t.Errorf("%s: err = %v", name, err)
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Errorf("%s: written outside: %v", name, entries)
		}
	}
	kaji := filepath.Join(root, ".kaji")
	link(outside, kaji)
	refused(".kaji")

	if err := os.Remove(kaji); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "data", "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	link(filepath.Join(root, "data"), kaji)
	file := filepath.Join(root, "data", "uploads", "a.png")
	link(filepath.Join(outside, "a.png"), file)
	refused("a.png")

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"one", "two"} {
		if err := s.WriteBytes(root, upload, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != text {
			t.Errorf("%q, %v", b, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, "data", "uploads", ".gitignore")); err != nil || string(b) != "*\n" {
		t.Errorf("%q, %v", b, err)
	}

	// A folder that somebody names in the file tree is another matter.
	link(outside, filepath.Join(root, "shared"))
	if err := s.WriteBytes(root, "shared/b.txt", []byte("x")); err != nil {
		t.Error(err)
	}
}
