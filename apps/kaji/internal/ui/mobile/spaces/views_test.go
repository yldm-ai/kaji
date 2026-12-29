//go:build !js

package spaces

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startSpacesOf(t *testing.T, nested bool, list ...protocol.Workspace) (*nsgotest.App, *state.AppState) {
	t.Helper()
	return startSpacesOn(t, core.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), nested, list...)
}

func startSpacesOn(t *testing.T, clock *core.ManualClock, nested bool, list ...protocol.Workspace) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				cx.Untrack(func() { s.ConnStatus.Set("connected") })
			}
		})
		navigation.Mount(s)
		navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabSpaces)
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		s.Workspaces.Set(list)
		s.Shell.SidebarNested.Set(nested)
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneView(cx, s)}}
	}, nsgotest.Size(390, 700), nsgotest.Idiom(core.IdiomPhone), nsgotest.Clock(clock))
	app.Settle()
	return app, s
}

func TestWorkspaceListLeadsWithTheTask(t *testing.T) {
	const branch = "kaji/workspace-4bcf"
	app, s := startSpacesOf(t, false, protocol.Workspace{ID: "draft", ProjectID: "kaji", Title: branch, Branch: branch})
	app.Post(func() {
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "release", WorkspaceID: "draft", Title: "Check release notes"}})
	})
	app.WaitFor("id:ws-row-draft >> text:Check release notes", 3*time.Second)
	if app.Exists("id:spaces-view-board") || app.Exists("id:spaces-view-archived") || app.Exists("id:spaces-view-all") {
		t.Fatal("secondary views took space above the projects")
	}
	app.Post(func() {
		list := append([]protocol.Workspace(nil), s.Workspaces.GetUntracked()...)
		list[0].TitleSource = protocol.TitleSourceUser
		s.Workspaces.Set(list)
	})
	app.WaitForGone("id:ws-row-draft >> text:Check release notes", 3*time.Second)
	app.Find("id:ws-row-draft >> text:" + branch)
}

func TestArchivedWorkspaceSearchFindsTheDisplayedTitle(t *testing.T) {
	const branch = "kaji/workspace-ef01"
	app, s := startSpacesOf(t, false, protocol.Workspace{ID: "past", ProjectID: "kaji", Title: branch, Branch: branch, Archived: true})
	app.Post(func() {
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "report", WorkspaceID: "past", Title: "Quarterly report", Archived: true}})
		s.ShowArchived.Set(true)
		s.SidebarFilter.Set("quarterly")
	})
	app.WaitFor("id:ws-row-past >> text:Quarterly report", 3*time.Second)
	app.Post(func() { s.SidebarFilter.Set("inventory") })
	app.WaitForGone("id:ws-row-past", 3*time.Second)
}

func TestWorkspaceHistoryDoesNotOpenTheAttentionSession(t *testing.T) {
	app, s := startSpacesOf(t, false, spaceOf("docs", "", false))
	app.Press("id:ws-history-docs")
	app.Settle()
	if got := navigation.Of(s.Shell).PhoneTop(); got.Page != navigation.PhoneSessions || got.ID != "docs" {
		t.Fatalf("workspace history opened %+v", got)
	}
}

func spaceOf(id, parent string, archived bool) protocol.Workspace {
	return protocol.Workspace{ID: id, Title: "Talk " + id, ProjectID: "kaji", ParentWorkspaceID: parent, Archived: archived, CreatedAt: time.Now(), UpdatedAt: time.Now()}
}

// TestPhoneSpacesArchiveHasNoNewSession goes to the archive of a project and back: only the live list starts conversations.
func TestPhoneSpacesArchiveHasNoNewSession(t *testing.T) {
	app, _ := startSpacesOf(t, false, spaceOf("a", "", false), spaceOf("old", "", true))
	const add = "id:spaces-new-kaji"
	for i, step := range []struct {
		chip, row string
		starts    bool
	}{{"", "a", true}, {"archived", "old", false}, {"all", "a", true}} {
		switch step.chip {
		case "archived":
			app.Press("id:sidebar-options")
			app.WaitFor("id:spaces-view-archived", 3*time.Second)
			app.Press("id:spaces-view-archived")
		case "all":
			app.Press("id:btn-mobile-back")
		}
		app.Settle()
		if !app.Exists("id:ws-row-" + step.row) {
			t.Fatalf("step %d: %s is not listed", i, step.row)
		}
		if app.Exists(add) != step.starts {
			t.Errorf("step %d (%q): the project's button to start a conversation shows: %v, want %v", i, step.chip, !step.starts, step.starts)
		}
	}
}

// TestPhoneSpacesNestAsSoonAsChosen turns nesting on and off while the list shows.
func TestPhoneSpacesNestAsSoonAsChosen(t *testing.T) {
	app, s := startSpacesOf(t, false, spaceOf("a", "", false), spaceOf("b", "a", false))
	inset := func() core.Points {
		return app.Find("id:ws-row-b >> text:Talk b").WindowFrame().Origin.X - app.Find("id:ws-row-a >> text:Talk a").WindowFrame().Origin.X
	}
	for i, on := range []bool{false, true, false} {
		app.Post(func() { s.Shell.SidebarNested.Set(on) })
		app.Settle()
		if got := inset(); (got > 1) != on {
			t.Errorf("step %d: nested %v, and b stands %v further in than a", i, on, got)
		}
	}
}

// TestPhoneSpacesOtherViewEndsChoosing begins to choose workspaces and opens the archive, whose rows open again on a tap.
func TestPhoneSpacesOtherViewEndsChoosing(t *testing.T) {
	app, _ := startSpacesOf(t, false, spaceOf("a", "", false), spaceOf("old", "", true))
	app.Press("id:sidebar-options")
	app.WaitFor("id:spaces-select", 3*time.Second)
	app.Press("id:spaces-select")
	app.WaitFor("id:sidebar-selection-bar", 3*time.Second)
	app.Settle()
	app.Press("id:sidebar-options")
	app.WaitFor("id:spaces-view-archived", 3*time.Second)
	app.Press("id:spaces-view-archived")
	app.Settle()
	if app.Exists("id:sidebar-selection-bar") {
		t.Error("the archive still chooses rows")
	}
}

// TestPhoneSpacesMuteMarkEndsWithTheMute waits for the end of a mute, which the host takes back only when something happens in the workspace.
func TestPhoneSpacesMuteMarkEndsWithTheMute(t *testing.T) {
	const wait = 1500 * time.Millisecond
	muted := spaceOf("a", "", false)
	end := time.Now().Add(wait)
	muted.Muted, muted.MutedUntil = true, &end
	app, _ := startSpacesOn(t, core.NewManualClock(time.Now()), false, muted)
	var views func(v *nsgotest.View) int
	views = func(v *nsgotest.View) int {
		n := 1
		for _, c := range v.Children {
			n += views(c)
		}
		return n
	}
	before := views(app.Find("id:ws-row-a"))
	time.Sleep(wait)
	app.Advance(2 * wait)
	app.Settle()
	if after := views(app.Find("id:ws-row-a")); after >= before {
		t.Errorf("the row has %d views after the mute, as many as the %d with its mark", after, before)
	}
}

func TestPhoneBoardFollowsTheSelectedProject(t *testing.T) {
	app, s := startSpacesOf(t, false,
		protocol.Workspace{ID: "one", ProjectID: "kaji", Title: "One", BoardStatus: protocol.BoardInReview},
		protocol.Workspace{ID: "two", ProjectID: "studio", Title: "Two", BoardStatus: protocol.BoardInReview},
	)
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "Kaji"}, {ID: "studio", Name: "Studio"}})
		s.Boards.ProjectID.Set("kaji")
	})
	app.Settle()
	app.Press("id:sidebar-options")
	app.WaitFor("id:spaces-view-board", 3*time.Second)
	app.Press("id:spaces-view-board")
	app.WaitFor("id:board-column-tab-in_review", 3*time.Second)
	app.Press("id:board-column-tab-in_review")
	app.WaitFor("id:kanban-open-one", 3*time.Second)
	if app.Exists("id:kanban-open-two") || app.Exists("id:kanban-empty") {
		t.Error("the first project shows unrelated work or an empty state")
	}
	app.Post(func() { s.Boards.ProjectID.Set("studio") })
	app.Settle()
	app.Find("id:kanban-open-two")
	if app.Exists("id:kanban-open-one") {
		t.Error("a workspace remained after switching projects")
	}
	app.Press("id:board-column-tab-done")
	app.WaitFor("id:kanban-empty", 3*time.Second)
}
