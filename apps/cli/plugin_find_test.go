//go:build unix

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPluginDirectoryCommands(t *testing.T) {
	repo := areaRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "tools", "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, repo, "tools/pack/kaji-plugin.yaml", "id: pack\nname: Pack\nversion: 1.0.0\n")
	testGit(t, repo, "add", "-A")
	testGit(t, repo, "commit", "-q", "-m", "pack")
	commit := strings.TrimSpace(testGit(t, repo, "rev-parse", "HEAD"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+repo+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/ann/tools.git")
	list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "plugins:\n  - {id: pack, name: Pack, description: Writes a packing list., author: Ann, source: 'git:ann/tools:tools/pack', ref: %s}\n  - {id: standup, name: Standup, description: Sums up., author: Kaji, source: 'git:yldm-ai/kaji:plugins/standup'}\n", commit)
	}))
	t.Cleanup(list.Close)
	d, err := server.Start(server.Options{HomeDir: filepath.Join(t.TempDir(), "home"), ListenAddr: "127.0.0.1:0", PluginDirectoryURL: list.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	if got := cliJSON[[]protocol.PluginCatalogEntry](t, d.Addr(), "plugin", "find", "PACKING"); len(got) != 1 || got[0].ID != "pack" || got[0].Ref != commit {
		t.Fatalf("%+v", got)
	}
	if got := cliJSON[[]protocol.PluginCatalogEntry](t, d.Addr(), "plugin", "find"); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	cliFails(t, d.Addr(), "neither a folder here nor a plugin of the directory", "plugin", "install", "nosuch")
	if p := cliJSON[protocol.PluginManifest](t, d.Addr(), "plugin", "install", "pack"); p.ID != "pack" || p.Installation == nil || p.Installation.Revision != commit {
		t.Fatalf("%+v", p)
	}
}
