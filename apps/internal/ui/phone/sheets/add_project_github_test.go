//go:build !js && !windows

package sheets

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestImportFromGitHub(t *testing.T) {
	for name, on := range map[string]struct {
		size  core.Size
		idiom core.Idiom
	}{
		"desktop": {core.Size{Width: 1100, Height: 760}, core.IdiomDesktop},
		"phone":   {core.Size{Width: 390, Height: 844}, core.IdiomPhone},
	} {
		t.Run(name, func(t *testing.T) {
			gh := githubtest.New(t)
			gh.AddGitRepo(t, "mona/rocket", "To the moon")
			gh.AddRepo("mona/ledger", "Accounts")
			app, st, home := modalstest.StartGitHubImport(t, gh, on.size, on.idiom, dialogs(on.idiom))

			app.WaitFor("id:add-project-github-client-id", 10*time.Second)
			app.Screenshot("add-project-github/" + name + "-signed-out")
			app.Type("id:add-project-github-client-id", githubtest.ClientID)
			app.Press("id:add-project-github-sign-in")
			app.WaitFor("id:add-project-github-code", 10*time.Second)
			if code := app.Find("id:add-project-github-code").Text; code != githubtest.UserCode {
				t.Fatalf("the dialog shows the code %q", code)
			}
			app.Settle()
			app.Screenshot("add-project-github/" + name + "-code")

			// A cancelled sign-in can be started again, now without the client ID.
			app.Press("id:add-project-github-cancel")
			app.WaitForGone("id:add-project-github-code", 10*time.Second)
			if app.Exists("id:add-project-github-client-id") {
				t.Fatal("the host did not keep the client ID")
			}
			app.Press("id:add-project-github-sign-in")
			app.WaitFor("id:add-project-github-code", 10*time.Second)
			gh.Approve()

			app.WaitFor("id:add-project-github-repo-mona/ledger", 30*time.Second)
			app.Type("id:add-project-github-search", "moon")
			app.WaitForGone("id:add-project-github-repo-mona/ledger", 10*time.Second)
			app.Press("id:add-project-github-repo-mona/rocket")
			app.Settle()
			app.Screenshot("add-project-github/" + name + "-repositories")
			app.Press("id:add-project-submit")
			app.WaitForGone("id:add-project-submit", 30*time.Second)
			p := st.Home.Project()
			if p == nil || filepath.Base(p.Path) != "rocket" || !strings.HasPrefix(p.Path, filepath.Join(home, "projects")) {
				t.Fatalf("imported %+v, want a folder below %s", p, home)
			}
			if nav := st.ActiveNav.GetUntracked(); nav != state.NavHome {
				t.Fatalf("the import led to %s", nav)
			}

			// Once GitHub refuses the token, the tab offers the sign-in again and says why.
			gh.Revoke()
			if _, err := st.Client().GitHubRepos(t.Context(), protocol.GitHubRepoListRequest{Refresh: true}); err == nil {
				t.Fatal("the revoked token still lists repositories")
			}
			app.Post(func() { st.Shell.AddProjectOpen.Set(true) })
			app.WaitFor("id:add-project-github-sign-in", 10*time.Second)
			app.WaitFor("id:add-project-dialog >> text:/sign in again/", 5*time.Second)
		})
	}
}
