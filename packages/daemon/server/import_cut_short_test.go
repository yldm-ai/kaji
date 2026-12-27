//go:build !js

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The computer lost its power while kaji daemon import had the old database moved away. The daemon starts with the data from before the import, not with an empty database.
func TestStartTakesBackAnImportCutShort(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveProject(protocol.Project{ID: "p1", Name: "mine", Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	half := filepath.Join(home, "backups", "half-before-import-20260102-030405")
	if err := os.MkdirAll(half, 0o700); err != nil {
		t.Fatal(err)
	}
	note, _ := json.Marshal(map[string]any{"from": filepath.Join(home, ".import-1"), "names": []string{"kaji.db"}, "had": []string{"kaji.db"}, "brings": []string{"kaji.db"}})
	if err := os.WriteFile(filepath.Join(half, "swap.json"), note, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(home, "kaji.db"), filepath.Join(half, "kaji.db")); err != nil {
		t.Fatal(err)
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	projects, err := d.store.ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].ID != "p1" {
		t.Fatalf("projects = %+v", projects)
	}
	if _, err := os.Lstat(half); !os.IsNotExist(err) {
		t.Fatalf("the half import is still there: %v", err)
	}
}
