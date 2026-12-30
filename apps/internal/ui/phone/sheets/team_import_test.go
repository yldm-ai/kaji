//go:build !js && !windows

package sheets

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
)

// TestTeamImportsRepositoriesOfAnOrganization chooses two repositories of an organization that nobody pushed to lately, so that 60 others come before them.
func TestTeamImportsRepositoriesOfAnOrganization(t *testing.T) {
	for name, on := range map[string]struct {
		size  core.Size
		idiom core.Idiom
	}{
		"desktop": {core.Size{Width: 1100, Height: 760}, core.IdiomDesktop},
		"phone":   {core.Size{Width: 390, Height: 844}, core.IdiomPhone},
	} {
		t.Run(name, func(t *testing.T) {
			gh := githubtest.New(t)
			for i := range 60 {
				gh.AddRepo(fmt.Sprintf("mona/repo-%02d", i), "")
			}
			gh.AddGitRepo(t, "acme/shop", "The web store")
			gh.AddGitRepo(t, "acme/ledger", "Accounts")
			app, st, _ := modalstest.StartGitHubImport(t, gh, on.size, on.idiom, dialogs(on.idiom))
			app.Post(func() {
				st.Shell.AddProjectOpen.Set(false)
				st.Shell.TeamImportOpen.Set(true)
			})
			app.WaitFor("id:team-import-client-id", 10*time.Second)
			if on.idiom == core.IdiomPhone {
				app.Settle()
				for _, sel := range []string{"id:team-import-dialog >> text:" + locales.TeamImportConnect(st.Scope), "id:team-import-client-id"} {
					if x := app.Find(sel).Frame.Origin.X; x < phone.Inset {
						t.Errorf("%s starts %v from the edge of the sheet, want %v", sel, x, phone.Inset)
					}
				}
			}
			app.Type("id:team-import-client-id", githubtest.ClientID)
			app.Press("id:team-import-connect")
			app.WaitFor("id:team-import-code", 10*time.Second)
			gh.Approve()

			app.WaitFor("id:team-import-org-acme", 30*time.Second)
			app.Press("id:team-import-org-acme")
			app.WaitFor("id:team-import-repo-acme/shop", 10*time.Second)
			if app.Exists("id:team-import-repo-mona/repo-00") {
				t.Fatal("a repository of somebody else shows")
			}
			// The way back leads to the organizations.
			app.Press("id:team-import-org-back")
			app.WaitFor("id:team-import-org-mona", 5*time.Second)
			app.Press("id:team-import-org-acme")
			app.WaitFor("id:team-import-repo-acme/shop", 10*time.Second)
			app.Press("id:team-import-repo-acme/shop")
			app.Press("id:team-import-repo-acme/ledger")
			app.Settle()
			app.Press("id:team-import-submit")
			app.WaitForGone("id:team-import-submit", 60*time.Second)
			list, err := st.Client().ListProjects(t.Context())
			if err != nil || len(list) != 2 {
				t.Fatalf("projects %+v, %v", list, err)
			}
		})
	}
}

// TestTeamImportSaysWhatFailed has GitHub fail to list the repositories at first, and then one of two repositories that cannot be cloned.
func TestTeamImportSaysWhatFailed(t *testing.T) {
	for name, on := range map[string]struct {
		size  core.Size
		idiom core.Idiom
	}{
		"desktop": {core.Size{Width: 1100, Height: 760}, core.IdiomDesktop},
		"phone":   {core.Size{Width: 390, Height: 844}, core.IdiomPhone},
	} {
		t.Run(name, func(t *testing.T) {
			gh := githubtest.New(t)
			gh.AddGitRepo(t, "acme/shop", "The web store")
			gh.AddRepo("acme/empty", "")
			var mended atomic.Bool
			forward := gh.Config.Handler
			gh.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/user/repos") && !mended.Load() {
					http.Error(w, `{"message":"unicorn"}`, http.StatusBadGateway)
					return
				}
				forward.ServeHTTP(w, r)
			})
			app, st, _ := modalstest.StartGitHubImport(t, gh, on.size, on.idiom, dialogs(on.idiom))
			app.Post(func() {
				st.Shell.AddProjectOpen.Set(false)
				st.Shell.TeamImportOpen.Set(true)
			})
			app.WaitFor("id:team-import-client-id", 10*time.Second)
			app.Type("id:team-import-client-id", githubtest.ClientID)
			app.Press("id:team-import-connect")
			app.WaitFor("id:team-import-code", 10*time.Second)
			gh.Approve()

			app.WaitFor("id:team-import-retry", 30*time.Second)
			if app.Exists("text:" + locales.TeamImportNone(st.Scope)) {
				t.Error("a list that did not come reads as an account without organizations")
			}
			mended.Store(true)
			app.Press("id:team-import-retry")
			app.WaitFor("id:team-import-org-acme", 30*time.Second)
			app.Press("id:team-import-org-acme")
			app.WaitFor("id:team-import-repo-acme/shop", 10*time.Second)
			app.Press("id:team-import-repo-acme/shop")
			app.Press("id:team-import-repo-acme/empty")
			app.Settle()
			app.Press("id:team-import-submit")
			said := app.WaitFor("text:/Could not import 1 repository: acme.empty/", 60*time.Second).Text
			if _, reason, _ := strings.Cut(said, "\n"); strings.TrimSpace(reason) == "" {
				t.Errorf("the dialog says %q without a reason", said)
			}
			app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:team-import-submit") })
			if !app.Exists("id:team-import-submit >> text:" + locales.TeamImportSubmit(st.Scope, 1)) {
				t.Error("the next try would import again what is there")
			}
		})
	}
}
