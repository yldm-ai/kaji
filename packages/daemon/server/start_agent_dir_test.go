//go:build !js

package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAgentForDirIsThatOfTheProject(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	root := t.TempDir()
	host := d.cfgMgr.Config().DefaultProvider
	outer, err := d.store.SaveProject(protocol.Project{ID: "outer", Name: "outer", Path: root, Agent: protocol.ProjectAgent{Provider: "codex", Model: "big"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.SaveProject(protocol.Project{ID: "inner", Name: "inner", Path: filepath.Join(root, "inner")}); err != nil {
		t.Fatal(err)
	}
	worktree := t.TempDir()
	if _, err := d.store.SaveWorkspace(protocol.Workspace{ID: "wt", Cwd: worktree, ProjectID: outer.ID}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	for dir, want := range map[string]string{
		link:                              "codex",
		filepath.Join(link, "web"):        "codex",
		filepath.Join(link, "inner", "x"): host,
		root:                              "codex",
		filepath.Join(root, "web"):        "codex",
		worktree:                          "codex",
		filepath.Join(root, "inner", "x"): host,
		t.TempDir():                       host,
	} {
		if got := d.agentForDir(dir); got.Provider != want {
			t.Errorf("%s runs %+v, want %s", dir, got, want)
		}
	}
}
