package mcp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestVisualPageAndLinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	kaji := filepath.Join(root, ".kaji")
	if err := os.Symlink(outside, kaji); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	if err := writeVisualPage(root, "id", []byte("page")); err == nil || !strings.Contains(err.Error(), ".kaji") || !strings.Contains(err.Error(), "is a link that leads out of") {
		t.Errorf("err = %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("written outside: %v", entries)
	}

	if err := os.Remove(kaji); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "data"), kaji); err != nil {
		t.Fatal(err)
	}
	if err := writeVisualPage(root, "id", []byte("page")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(protocol.VisualPath("id")))); err != nil || string(b) != "page" {
		t.Errorf("%q, %v", b, err)
	}
}
