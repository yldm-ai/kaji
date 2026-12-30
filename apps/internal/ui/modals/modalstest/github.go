//go:build !js && !windows

package modalstest

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// StartGitHubImport opens the GitHub tab on a host that asks gh instead of GitHub.
func StartGitHubImport(t *testing.T, gh *githubtest.Server, size core.Size, idiom core.Idiom, dialog Mount) (*nsgotest.App, *state.AppState, string) {
	t.Helper()
	// The host has no GitHub sign-in of its own.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", GitHub: &server.GitHubOptions{WebURL: gh.URL, APIURL: gh.APIURL()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return dialog(cx, st)
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitUntil(30*time.Second, func() bool { return st.ServerInfo.GetUntracked().Features.ProjectImport })
	app.Post(func() {
		st.Shell.AddProjectTab.Set(state.AddProjectGitHub)
		st.Shell.AddProjectOpen.Set(true)
	})
	return app, st, home
}
