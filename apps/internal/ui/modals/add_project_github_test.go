//go:build !js && !windows

package modals

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/packages/daemon/repo/githubauth/githubtest"
)

func TestSignOutOfGitHub(t *testing.T) {
	gh := githubtest.New(t)
	app, _, _ := modalstest.StartGitHubImport(t, gh, core.Size{Width: 1100, Height: 760}, core.IdiomDesktop, addProjectDialog)
	app.WaitFor("id:add-project-github-client-id", 10*time.Second)
	app.Type("id:add-project-github-client-id", githubtest.ClientID)
	app.Press("id:add-project-github-sign-in")
	app.WaitFor("id:add-project-github-code", 10*time.Second)
	gh.Approve()
	app.WaitFor("id:add-project-github-sign-out", 30*time.Second)
	app.WaitFor("text:No repository matches", 10*time.Second)
	app.Press("id:add-project-github-sign-out")
	app.WaitFor("id:add-project-github-sign-in", 10*time.Second)
	if app.Exists("id:add-project-github-search") {
		t.Fatal("the repositories still show after signing out")
	}
}

// TestAFailedRepositoryListIsNotAskedForAgain signs in to a GitHub that cannot list the repositories, leaves the dialog open on the error, and asks again once GitHub can.
func TestAFailedRepositoryListIsNotAskedForAgain(t *testing.T) {
	gh := githubtest.New(t)
	gh.AddGitRepo(t, "mona/rocket", "To the moon")
	api, err := url.Parse(gh.URL)
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	var mended atomic.Bool
	forward := httputil.NewSingleHostReverseProxy(api)
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/user/repos") && !mended.Load() {
			asked.Add(1)
			http.Error(w, `{"message":"unicorn"}`, http.StatusBadGateway)
			return
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(failing.Close)
	app, _, _ := modalstest.StartGitHubImport(t, &githubtest.Server{Server: failing}, core.Size{Width: 1100, Height: 760}, core.IdiomDesktop, addProjectDialog)
	app.WaitFor("id:add-project-github-client-id", 10*time.Second)
	app.Type("id:add-project-github-client-id", githubtest.ClientID)
	app.Press("id:add-project-github-sign-in")
	app.WaitFor("id:add-project-github-code", 10*time.Second)
	gh.Approve()
	app.WaitUntil(30*time.Second, func() bool { return asked.Load() > 0 })
	first := asked.Load()
	// A search that repeats itself comes every quarter of a second.
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && asked.Load() < first+4; {
		app.Settle()
		time.Sleep(50 * time.Millisecond)
	}
	if n := asked.Load(); n >= first+4 {
		t.Errorf("the failed list was asked for %d more times without a word typed", n-first)
	}
	mended.Store(true)
	app.WaitFor("id:add-project-github-retry", 3*time.Second)
	app.Press("id:add-project-github-retry")
	app.WaitFor("id:add-project-github-repo-mona/rocket", 30*time.Second)
	if app.Exists("id:add-project-github-retry") {
		t.Error("the list that arrived can still be asked for again")
	}
}
