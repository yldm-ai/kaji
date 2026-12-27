//go:build !js

package navigation

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// searchMatch waits for a match in session id and returns its selector: the title is at 0, the prompt at 1. The other computers are asked once the typing has paused, which the clock of a test does not do by itself.
func searchMatch(app *nsgotest.App, id string) string {
	app.Advance(350 * time.Millisecond)
	var match string
	app.WaitUntil(10*time.Second, func() bool {
		for _, at := range []string{"-0", "-1"} {
			if match = "id:chat-search-result-" + id + at; app.Exists(match) {
				return true
			}
		}
		return false
	})
	return match
}

// CrossHostSearch: the conversation search finds what another computer has, names that computer on the match, opens the match there, and says which computer it could not ask once that one is gone.
func CrossHostSearch(t *testing.T) {
	s := seedCrossHost(t)
	app := startCrossHostApp(t, s)
	waitPermission(t, app, s.remoteCli, s.deploy.Session.ID)
	app.WaitFor("id:home-dispatch-input", 15*time.Second)
	// A search asks the computers the app knows of when it starts.
	app.WaitFor("id:home-row-"+state.RemoteHostKey(s.host.ID, s.deploy.Workspace.ID), 15*time.Second)

	// 1. A conversation of the active computer has no computer named.
	app.Key("mod+shift+f")
	app.WaitFor("id:chat-search-dialog", 3*time.Second)
	app.Type("id:chat-search-input", "question about storage")
	searchMatch(app, s.storage.Session.ID)
	if app.Exists("id:chat-search-host") {
		t.Fatal("a match of the active computer names it")
	}

	// 2. One of the build server names that computer and opens there.
	app.Clear("id:chat-search-input")
	app.Type("id:chat-search-input", "shell verification")
	match := searchMatch(app, s.deploy.Session.ID)
	app.WaitFor("id:chat-search-host >> text:Build Server >> nth=0", 3*time.Second)
	if app.Exists("id:chat-search-unasked") {
		t.Fatal("a computer counts as not searched though both answered")
	}
	app.HoverOut()
	app.Settle()
	app.Screenshot("session-search-query/other-computer")
	app.Press(match)
	app.WaitForGone("id:chat-search-dialog", 3*time.Second)
	app.WaitFor("id:workspace-surface", 20*time.Second)
	app.WaitFor("text:/Run shell verification/ >> nth=0", 20*time.Second)

	// 3. With the build server gone the search says so.
	s.remote.Close()
	fixture.ExpireToasts(app)
	app.Key("mod+shift+f")
	app.WaitFor("id:chat-search-dialog", 3*time.Second)
	app.Clear("id:chat-search-input")
	app.Type("id:chat-search-input", "shell")
	app.Advance(350 * time.Millisecond)
	if v := app.WaitFor("id:chat-search-unasked", 20*time.Second); !strings.Contains(v.Text, "Build Server") {
		t.Fatalf("the search says %q", v.Text)
	}
}
