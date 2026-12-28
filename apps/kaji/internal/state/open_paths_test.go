package state

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFindOpenTarget(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(rel string) string { return filepath.Join(base, filepath.FromSlash(rel)) }
	for _, rel := range []string{"shop/src/app.go", "shop/inner/main.go", "other/notes.txt"} {
		if err := os.MkdirAll(filepath.Dir(at(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at(rel), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"shop-link": "shop", "shop/out.txt": "other/notes.txt", "app-link.go": "shop/src/app.go"} {
		if err := os.Symlink(at(to), at(link)); err != nil {
			t.Skip("no links here:", err)
		}
	}
	workspaces := []protocol.Workspace{
		{ID: "old", Cwd: at("other"), Archived: true},
		{ID: "gone", Cwd: at("gone")},
		{ID: "shop", Cwd: at("shop-link")},
		{ID: "inner", Cwd: at("shop/inner")},
	}
	projects := []protocol.Project{{ID: "p", Path: at("shop-link") + "/src"}}
	for _, c := range []struct{ open, workspace, file, folder string }{
		{"shop", "shop", "", "shop"},
		{"shop-link", "shop", "", "shop"},
		{"shop/src/app.go", "shop", "src/app.go", "shop/src"},
		{"app-link.go", "shop", "src/app.go", "shop/src"},
		{"shop/inner/main.go", "inner", "main.go", "shop/inner"},
		{"shop/src", "", "", "shop-link/src"},
		{"shop/out.txt", "", "", "other"},
		{"other", "", "", "other"},
	} {
		got := findOpenTarget(at(c.open), workspaces, projects)
		id := ""
		if got.workspace != nil {
			id = got.workspace.ID
		}
		if got.err != nil || id != c.workspace || got.file != c.file || got.folder != at(c.folder) {
			t.Errorf("%s leads to workspace %q, file %q, folder %q, %v", c.open, id, got.file, got.folder, got.err)
		}
	}
	if got := findOpenTarget(at("gone/x.go"), workspaces, projects); got.err == nil || got.workspace != nil {
		t.Errorf("a missing file leads to %+v", got)
	}
}
