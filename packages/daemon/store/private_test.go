//go:build !js

package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestDatabaseIsPrivate keeps other users of the computer from reading a new database and one that earlier versions made.
func TestDatabaseIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no file modes")
	}
	home := t.TempDir()
	for _, name := range []string{"new", "of before"} {
		st, err := Open(home)
		if err != nil {
			t.Fatal(name, err)
		}
		if _, err := st.SaveProject(protocol.Project{ID: "p", Name: "Kaji", Path: home}); err != nil {
			t.Fatal(name, err)
		}
		files, _ := filepath.Glob(filepath.Join(home, "kaji.db*"))
		if len(files) != 3 {
			t.Errorf("%s: files = %v", name, files)
		}
		for _, file := range files {
			if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("%s: %s has mode %v, %v", name, filepath.Base(file), info.Mode(), err)
			}
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(home, "kaji.db"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
