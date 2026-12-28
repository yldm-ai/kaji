//go:build !js

package settings

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// PluginDirectory opens the plugin directory in Settings, looks at the code of a plugin and installs it.
func PluginDirectory(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ann", "GIT_AUTHOR_EMAIL=ann@example.com", "GIT_COMMITTER_NAME=Ann", "GIT_COMMITTER_EMAIL=ann@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	dir := filepath.Join(repo, "plugins", "travel-notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte("id: travel-notes\nname: Travel notes\nversion: 1.2.0\ndescription: Writes a packing list.\ncommands:\n  - {name: pack, description: Write a packing list, template: Write a packing list}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "Travel notes")
	commit := git("rev-parse", "HEAD")
	// The daemon of this process finds the repository here instead of on GitHub.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+filepath.ToSlash(repo)+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/ann-travels/tools.git")

	var asked atomic.Int32
	list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		fmt.Fprintf(w, "plugins:\n  - {id: travel-notes, name: Travel notes, description: Writes a packing list., author: Ann, source: 'git:ann-travels/tools:plugins/travel-notes', ref: %s}\n  - {id: standup, name: Standup, description: Sums up what you did., author: Kaji, source: 'git:yldm-ai/kaji:plugins/standup'}\n", commit)
	}))
	t.Cleanup(list.Close)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", PluginDirectoryURL: list.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})

	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "plugins")
	app.WaitFor("id:plugin-directory", 5*time.Second)
	app.Settle()
	app.Screenshot("plugin-directory/01-closed")
	if n := asked.Load(); n != 0 {
		t.Fatalf("the directory was read %d times before it was opened", n)
	}
	app.Press("id:plugin-directory")
	const row = "id:plugin-found-travel-notes"
	app.WaitFor(row+" >> text:Travel notes · Ann", 5*time.Second)
	app.WaitFor("id:plugin-found-standup", 3*time.Second)
	app.Settle()
	app.Screenshot("plugin-directory/02-open")
	app.Press("id:plugin-found-code-travel-notes")
	app.WaitUntil(3*time.Second, func() bool {
		return slices.Contains(app.OpenedURLs, "https://github.com/ann-travels/tools/tree/"+commit+"/plugins/travel-notes")
	})

	app.Press("id:plugin-found-install-travel-notes")
	app.WaitFor("id:plugin-found-installed-travel-notes", 20*time.Second)
	app.WaitFor("id:plugins-installed >> text:Travel notes v1.2.0", 5*time.Second)
	app.WaitFor("id:plugin-found-install-standup", 3*time.Second)
	app.Settle()
	app.Screenshot("plugin-directory/03-installed")
	app.Press("id:plugin-directory")
	app.WaitForGone(row, 3*time.Second)
}
