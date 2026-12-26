//go:build !js

package move

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestNoReplace(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(at(name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(at("folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"b", "folder"} {
		if err := NoReplace(at("a"), at(to)); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("moved over %s: %v", to, err)
		}
	}
	// An empty folder is replaced by a plain rename of another one.
	if err := os.Mkdir(at("other"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := NoReplace(at("folder"), at("other")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a folder moved over another: %v", err)
	}
	if err := NoReplace(at("a"), at("c")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(at("c")); err != nil || string(b) != "a" {
		t.Fatalf("c = %q %v", b, err)
	}
	if err := NoReplace(at("missing"), at("d")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a missing file: %v", err)
	}
}
