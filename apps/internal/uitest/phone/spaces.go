//go:build !js

package phone

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startSpaces opens the phone on the Spaces page of a computer named name with the workspaces of fixture.SeedSpaces on it.
func startSpaces(t *testing.T, name string, storage map[string]string) (*nsgotest.App, *state.AppState) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	var clock func() time.Time
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		clock = cx.Now
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.Phone.Of(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(storage))
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:sidebar-empty-new", 8*time.Second)
	// The host's first lists would replace the ones set here; they arrive with its providers.
	fixture.WaitState(t, app, 8*time.Second, func() bool { return len(st.Providers.GetUntracked()) > 0 })
	app.Settle()
	fixture.SeedSpaces(app, st, clock, name)
	return app, st
}

// MobileSpaces covers the phone's Spaces page: the workspaces by project under the pinned ones, each with what it waits on; sections and nested workspaces that fold; a label that filters the list and clears; the filter field; selecting rows from their menu; grouping by status; and targets that fit a finger and a narrow screen.
func MobileSpaces(t *testing.T) {
	app, st := startSpaces(t, "Mac Studio", nil)
	row := func(id string) string { return "id:ws-row-" + id }
	top := func(id string) core.Points { return app.Find("id:" + id).WindowFrame().Origin.Y }
	app.Screenshot("spaces/list")
	app.Find("id:ws-history-fix >> text:Sessions")
	app.WaitFor("id:spaces-glance", 2*time.Second)
	app.WaitFor("id:spaces-projects", 2*time.Second)
	app.WaitFor("id:spaces-recent", 2*time.Second)
	app.WaitFor("id:spaces-glance-waiting >> text:2", 2*time.Second)
	app.WaitFor("id:spaces-glance-running >> text:4", 2*time.Second)
	app.WaitFor("id:spaces-glance-failed >> text:1", 2*time.Second)
	app.WaitFor("id:spaces-glance-unread >> text:2", 2*time.Second)

	// 1. Pinned comes first, then the projects from the one with the most urgent workspace on, and the status words name only what waits on the user.
	for _, pair := range [][2]string{{"spaces-projects", "spaces-recent"}, {"spaces-recent", "sidebar-group-pinned"}, {"sidebar-group-pinned", "sidebar-group-project:billing"}, {"sidebar-group-project:billing", "sidebar-group-project:kaji"}, {"sidebar-group-project:kaji", "sidebar-group-project:site"}} {
		if top(pair[0]) >= top(pair[1]) {
			t.Fatalf("%s is not above %s", pair[0], pair[1])
		}
	}
	for id, word := range map[string]string{"fix": "Approval", "pages": "Question", "vite": "Failed", "search": "Working"} {
		app.WaitFor(row(id)+" >> text:"+word, 2*time.Second)
	}
	app.WaitFor(row("relay")+" >> text:+128", 2*time.Second)
	app.WaitFor(row("relay")+" >> text:−41", 2*time.Second)

	// 2. Nothing is clipped at either width and every control takes a finger.
	for _, width := range []core.Points{320, 390} {
		app.Resize(width, 844)
		app.Settle()
		for _, sel := range []string{"id:sidebar-search", "id:sidebar-options", "id:open-settings", "id:compose-key", "id:spaces-glance-all", "id:spaces-glance-waiting", "id:spaces-project-card-billing", "id:spaces-project-new-billing", "id:spaces-recent-row-local-fix", "id:sidebar-section-project:kaji", "id:spaces-new-kaji", row("fix"), "id:ws-history-fix", row("search-ui"), "id:ws-tree-toggle-search", "id:ws-label-pages-backend", "id:ws-label-pages-customer"} {
			if f := app.Find(sel).WindowFrame(); f.Size.Width < 44 || f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > width+.5 {
				t.Fatalf("%s is clipped or too small at %v: %v", sel, width, f)
			}
		}
	}

	// 2b. Status-at-a-glance pill and project card filter the list in one tap and clear cleanly.
	app.Press("id:spaces-glance-failed")
	app.WaitFor(row("vite"), 2*time.Second)
	app.WaitForGone(row("fix"), 2*time.Second)
	app.Press("id:spaces-glance-failed")
	app.WaitFor(row("fix"), 2*time.Second)
	app.Press("id:spaces-project-card-billing")
	app.WaitFor("id:spaces-project-filter >> text:billing-api", 2*time.Second)
	app.WaitFor(row("pages"), 2*time.Second)
	app.WaitForGone(row("fix"), 2*time.Second)
	app.Press("id:spaces-project-filter-clear")
	app.WaitFor(row("fix"), 2*time.Second)

	// 3. A section and a parent workspace fold and open again.
	app.Press("id:sidebar-section-project:billing")
	app.WaitForGone(row("pages"), 2*time.Second)
	app.WaitFor("id:sidebar-section-project:billing >> text:2", 2*time.Second)
	app.Press("id:sidebar-section-project:billing")
	app.WaitFor(row("pages"), 2*time.Second)
	// A folded parent says what waits for the user under it, and so does its project. A session that goes on by itself when its usage limit resets waits for nobody.
	app.Press("id:ws-tree-toggle-search")
	app.WaitForGone(row("search-ui"), 2*time.Second)
	app.WaitFor(row("search"), 2*time.Second)
	app.Settle()
	if app.Exists("id:ws-tree-waits-search") {
		t.Error("the folded parent asks for the user, but the session under it goes on by itself")
	}
	app.Post(func() {
		sessions := slices.Clone(st.Sessions.GetUntracked())
		for i := range sessions {
			if sessions[i].WorkspaceID == "search-perf" {
				sessions[i].Status, sessions[i].UsageLimit = protocol.SessionStatusIdle, nil
				sessions[i].PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q-search-perf"}}
			}
		}
		st.Sessions.Set(sessions)
	})
	app.WaitFor("id:ws-tree-waits-search", 2*time.Second)
	if label := app.Find("id:ws-tree-toggle-search").Props.Label; !strings.HasSuffix(label, ", Has a question") {
		t.Errorf("the folded parent says %q, want what waits under it", label)
	}
	app.Settle()
	app.Screenshot("spaces/folded")
	if label := app.Find("id:sidebar-section-project:kaji").Props.Label; !strings.HasSuffix(label, ", 1 waiting") {
		t.Errorf("with a folded parent the project says %q, want what waits under it", label)
	}
	app.Press("id:ws-tree-toggle-search")
	app.WaitFor(row("search-ui"), 2*time.Second)
	app.WaitForGone("id:ws-tree-waits-search", 2*time.Second)

	// 4. A row's label filters the list and the line over it clears the filter.
	app.Press("id:ws-label-pages-backend")
	app.WaitFor("id:sidebar-label-filter >> text:backend", 2*time.Second)
	app.WaitForGone(row("fix"), 2*time.Second)
	app.WaitFor(row("pages"), 2*time.Second)
	app.Press("id:sidebar-label-filter-clear")
	app.WaitFor(row("fix"), 2*time.Second)

	// 5. The filter field narrows by title and its close gives the list back.
	app.Press("id:sidebar-search")
	app.WaitFor("id:sidebar-filter", 2*time.Second)
	app.Type("id:sidebar-filter", "invoice")
	app.WaitForGone(row("fix"), 2*time.Second)
	app.WaitFor(row("invoice"), 2*time.Second)
	app.Type("id:sidebar-filter", "nothing like it")
	app.WaitFor("text:No matches", 2*time.Second)
	app.Press("id:sidebar-filter-close")
	app.WaitForGone("id:sidebar-filter", 2*time.Second)
	app.WaitFor(row("fix"), 2*time.Second)

	// 6. Select in a row's menu starts choosing rows, which a tap then adds. The menu has no command for the windows and tabs a phone does not have.
	app.Post(func() { st.OpenWorkspaceTabs.Set([]string{"relay", "fix"}) })
	if fixture.Headless() {
		app.LongPress(row("fix"))
	} else {
		app.RightClick(row("fix"))
	}
	app.WaitFor("id:ws-menu-more-fix", 3*time.Second)
	app.Press("id:ws-menu-more-fix")
	app.WaitFor("id:ws-menu-select-fix", 3*time.Second)
	for _, sel := range []string{"id:ws-menu-tab-fix", "text:Open in new window"} {
		if app.Exists(sel) {
			t.Errorf("the menu offers %s", sel)
		}
	}
	app.Press("id:ws-menu-select-fix")
	app.WaitFor("id:ws-picked-fix", 3*time.Second)
	app.WaitForGone("id:ws-menu-select-fix", 3*time.Second)
	app.Press(row("relay"))
	app.WaitFor("id:sidebar-selection-bar >> text:2 selected", 3*time.Second)
	app.Settle()
	for id, chosen := range map[string]bool{"fix": true, "relay": true, "pages": false} {
		if app.Find(row(id)).Props.Selected != chosen {
			t.Errorf("%s says it is chosen: %v", id, !chosen)
		}
	}
	// The menu loads the seeded project's actions from the empty test daemon. Its error toast covers the selection bar on a native window.
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("spaces/selecting")
	app.Press("id:btn-selection-more")
	app.WaitFor("id:selection-label-backend", 3*time.Second)
	app.Settle()
	app.Screenshot("spaces/selecting-menu")
	app.Key("escape")
	app.WaitForGone("id:selection-label-backend", 3*time.Second)
	app.Press("id:btn-selection-clear")
	app.WaitForGone("id:sidebar-selection-bar", 3*time.Second)
	if app.Find(row("fix")).Props.Selected {
		t.Error("a row that is no longer chosen says it is")
	}

	// 7. The list can follow the status instead, as Home does.
	fixture.SidebarOption(app, "sidebar-group-status")
	app.WaitFor("id:sidebar-group-inbox:"+state.InboxNeedsYou+" >> "+row("pages"), 3*time.Second)
	if label := app.Find("id:sidebar-section-inbox:" + state.InboxNeedsYou).Props.Label; strings.Contains(label, "waiting") {
		t.Errorf("the group of what waits says a second time that it waits: %q", label)
	}
	fixture.SidebarOption(app, "sidebar-group-project")
	app.WaitFor("id:sidebar-group-project:billing >> "+row("pages"), 3*time.Second)

	// The page's options read everything at once.
	app.Press("id:sidebar-options")
	app.WaitFor("id:spaces-read-all", 3*time.Second)
	app.ScrollIntoView("id:spaces-read-all")
	app.Settle()
	app.Screenshot("spaces/read-all")
	app.Key("escape")
	app.WaitForGone("id:spaces-read-all", 3*time.Second)

	// 8. While the host does not answer the list stays, and what needs the host is off.
	app.Post(func() { st.ConnStatus.Set("disconnected") })
	app.Settle()
	if app.Exists("id:phone-offline") {
		t.Fatal("a connection lost this moment counts as offline")
	}
	app.FastForward(20 * time.Second)
	app.WaitFor("id:phone-offline", 3*time.Second)
	app.WaitFor(row("fix"), 2*time.Second)
}
