//go:build !js

package sidebar

import (
	"fmt"
	"slices"
	"testing"
	"time"

	_ "github.com/nsgo-dev/nsgo" // Link the on-device test host.
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestDesktopSessionSearch(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(2, 5)
	rows[0].Title = "Workbench"
	for i, title := range []string{"Export a report", "Review the export", "Export options", "Fix a timeout", "Export a draft"} {
		sessions[i].Title = title
	}
	sessions[3].LastUserText = "Check export performance"
	sessions[4].Archived = true
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects)
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions)
		s.Shell.SidebarGrouping.Set(state.SidebarGroupStatus)
		s.SelectedWorkspaceID.Set(rows[1].ID)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(248, 780), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	app.Type("id:sidebar-filter", "export")
	app.Settle()
	app.Screenshot("sidebar/preview")
	if !app.Exists("id:sidebar-hit-se-0000-0") || !app.Exists("id:sidebar-hit-se-0000-2") || app.Exists("id:sidebar-hit-se-0000-3") {
		t.Fatal("the preview should show the three newest matching conversations")
	}
	if !app.Exists("id:sidebar-section-inbox:working") || app.Exists("id:ws-row-ws-0000") {
		t.Fatal("the matching working group should retain its collapsed state")
	}
	app.Press("id:sidebar-section-inbox:working")
	app.Settle()
	if !app.Exists("id:ws-row-ws-0000") {
		t.Fatal("the workspace was missing after expanding the working group")
	}
	app.Press("id:sidebar-scope-sessions")
	app.Settle()
	app.Screenshot("sidebar/sessions")
	if !app.Exists("id:sidebar-hit-se-0000-3 >> text:Check export performance") {
		t.Error("a message match should show why this session was found")
	}
	if app.Exists("id:ws-row-ws-0000") || !app.Exists("id:sidebar-hit-se-0000-3") || app.Exists("id:sidebar-hit-se-0000-4") {
		t.Fatal("expected all matching live sessions and no workspaces")
	}
	app.Press("id:sidebar-hit-se-0000-3")
	app.Settle()
	app.Post(func() {
		if s.SelectedWorkspaceID.GetUntracked() != rows[0].ID || s.SelectedSessionID.GetUntracked() != sessions[3].ID || s.ActivePane.GetUntracked() != state.PaneChat {
			t.Error("the matching conversation did not open")
		}
		if s.ChatSearchQuery.GetUntracked() != "" || s.ChatSearchOpen.GetUntracked() {
			t.Error("typing must not start global search")
		}
	})
	app.Settle()
	app.Press("id:sidebar-scope-all")
	app.Settle()
	if !app.Exists("id:ws-row-ws-0000") || app.Exists("id:ws-row-ws-0001") {
		t.Fatal("switching scopes lost the filter")
	}
	app.Press("id:sidebar-scope-sessions")
	app.Settle()
	app.Press("id:sidebar-filter-clear")
	app.Settle()
	if app.Exists("id:sidebar-scope-sessions") || !app.Exists("id:workbench-group-status") || !app.Exists("id:ws-row-ws-0001") {
		t.Fatal("clearing search did not restore the status groups")
	}
	app.Type("id:sidebar-filter", "export")
	app.Settle()
	if !app.Exists("id:ws-row-ws-0000") {
		t.Fatal("a new search should start in All")
	}
	app.Post(func() {
		more := slices.Clone(sessions)
		for i := 0; i < 50; i++ {
			more = append(more, protocol.SessionSnapshot{ID: fmt.Sprintf("old-%02d", i), WorkspaceID: rows[0].ID, Title: "Export queue"})
		}
		s.Sessions.Set(more)
	})
	app.Settle()
	app.Press("id:sidebar-scope-sessions")
	app.Settle()
	if !app.Exists("id:sidebar-more-sessions") || app.Exists("id:sidebar-hit-old-49") {
		t.Fatal("a broad query should mount only the first page")
	}
	app.Scroll("id:sidebar-scroll", 4000)
	app.Settle()
	app.Press("id:sidebar-more-sessions")
	app.Settle()
	if app.Exists("id:sidebar-more-sessions") || !app.Exists("id:sidebar-hit-old-49") {
		t.Fatal("show more did not reveal the remaining sessions")
	}
	app.Press("id:sidebar-search-chats")
	app.Settle()
	app.Post(func() {
		if s.ChatSearchQuery.GetUntracked() != "export" || !s.ChatSearchOpen.GetUntracked() {
			t.Error("global search did not receive the sidebar query")
		}
	})
	app.Settle()
}

// A double click on a workspace opens it and asks for its name, and its menu copies its branch and its pull request's number, each while there is one.
func TestWorkspaceRowByMouse(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(2, 1)
	rows[0].CheckoutStatus = &protocol.CheckoutStatus{Branch: "fix/export", PullRequest: &protocol.PullRequestInfo{Forge: "gitlab", Number: 91}}
	rows[1].Branch = ""
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects[:1])
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions)
		s.SelectedWorkspaceID.Set(rows[1].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(248, 780), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	at := "id:ws-row-" + rows[0].ID
	app.Press(at)
	app.Settle()
	app.Advance(2 * time.Second)
	if id := s.RenameWorkspaceID.GetUntracked(); id != "" {
		t.Fatalf("one click asks for the name of %q", id)
	}
	app.DoublePress(at)
	app.Settle()
	if s.RenameWorkspaceID.GetUntracked() != rows[0].ID || s.SelectedWorkspaceID.GetUntracked() != rows[0].ID {
		t.Errorf("a double click asks for the name of %q", s.RenameWorkspaceID.GetUntracked())
	}
	for item, want := range map[string]string{"copy-branch": "fix/export", "copy-change-request": "!91"} {
		app.RightClick(at)
		app.Press("id:ws-menu-" + item + "-" + rows[0].ID)
		app.Settle()
		if app.Clipboard != want {
			t.Errorf("%s copied %q, want %q", item, app.Clipboard, want)
		}
	}
	app.RightClick("id:ws-row-" + rows[1].ID)
	app.WaitFor("id:ws-menu-rename-"+rows[1].ID, time.Second)
	if app.Exists("id:ws-menu-copy-branch-"+rows[1].ID) || app.Exists("id:ws-menu-copy-change-request-"+rows[1].ID) {
		t.Error("a workspace without a branch offers to copy one")
	}
}

func TestDesktopWorkspaceList(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(32, 1)
	for i := range rows {
		rows[i].ProjectID = projects[0].ID
		rows[i].ParentWorkspaceID = ""
		rows[i].Title = rows[i].Branch
	}
	projects[0].Name = "Workbench"
	for i, title := range []string{"Update dependencies", "Restore the draft", "Fix the export", "Review the report", "Check the layout", "Save the filters"} {
		sessions[5*(i+1)].Title = title
	}
	rows[1].TitleSource = protocol.TitleSourceUser
	sessions[0].Title = "Review the new sidebar"
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects[:1])
		s.Workspaces.Set(rows)
		s.RemoteWorkspaces.Set([]state.HostWorkspace{{HostID: "build", HostName: "Builder", Workspace: protocol.Workspace{ID: "remote", Title: "Release pipeline"}}})
		s.Sessions.Set(sessions)
		s.Shell.SidebarShowBranch.Set(true)
		s.SelectedWorkspaceID.Set(rows[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(248, 780), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	app.Screenshot("sidebar/titles")
	nav := app.Find("id:nav-home").WindowFrame()
	if !app.Exists("id:ws-row-ws-0000 >> text:Review the new sidebar") || !app.Exists("id:ws-branch-ws-0000") {
		t.Error("expected the session title and its branch")
	}
	if !app.Exists("id:ws-row-ws-0001 >> text:feat/task-0001") || app.Exists("id:ws-branch-ws-0001") {
		t.Error("a user title matching the branch should appear exactly once")
	}
	status := app.Find("id:ws-state-ws-0005").WindowFrame()
	counts := app.Find("id:ws-line-counts-ws-0005").WindowFrame()
	if counts.Origin.Y < status.Origin.Y+status.Size.Height || counts.Origin.X+counts.Size.Width < status.Origin.X {
		t.Errorf("line counts %+v must sit below the time %+v", counts, status)
	}
	list := app.Find("id:sidebar-list").WindowFrame()
	app.Scroll("id:sidebar-scroll", 480)
	app.Settle()
	app.Screenshot("sidebar/scrolled")
	if app.Find("id:sidebar-list").WindowFrame().Origin.Y >= list.Origin.Y {
		t.Fatal("the workspaces did not scroll")
	}
	if app.Find("id:nav-home").WindowFrame().Origin.Y != nav.Origin.Y || app.Exists("id:sidebar-list >> id:workbench-navigation") {
		t.Fatal("navigation moved with the workspace list")
	}
	app.Type("id:sidebar-filter", "dependencies")
	app.Settle()
	if !app.Exists("id:ws-row-ws-0005") || app.Exists("id:ws-row-ws-0000") {
		t.Fatal("search by session title did not isolate its workspace")
	}
	app.Screenshot("sidebar/filtered")
	if !app.Exists("id:sidebar-hit-se-0005-0") || app.Exists("id:sidebar-hit-se-0000-0") {
		t.Fatal("expected the matching session in the combined results")
	}
	app.Key("escape")
	app.Settle()
	if !app.Exists("id:ws-row-ws-0000") || app.Exists("id:sidebar-filter-clear") {
		t.Fatal("Escape did not restore the workspace list")
	}
	app.Type("id:sidebar-filter", "pipeline")
	app.Settle()
	if !app.Exists("id:sidebar-host-build") || app.Exists("id:sidebar-no-results") {
		t.Fatal("a remote match should not show an empty result")
	}
}

// TestWaitingWorkspaceKeepsItsName covers a row whose workspace waits for a whole swarm: the wait stands on the line under the name, and the name has as much room as in a row that only works.
func TestWaitingWorkspaceKeepsItsName(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(2, 1)
	since := time.Now().Add(-3 * time.Minute)
	ids := make([]string, 30)
	for i := range ids {
		ids[i] = fmt.Sprintf("worker-%d", i)
	}
	for i := range rows {
		rows[i].ProjectID, rows[i].Title, rows[i].TitleSource = projects[0].ID, "Harbour at sunset", protocol.TitleSourceUser
		sessions[i].Status, sessions[i].TurnStartedAt = protocol.SessionStatusRunning, &since
	}
	sessions[1].Status, sessions[1].WaitingOn = protocol.SessionStatusIdle, &protocol.SessionWaitingOn{SessionIDs: ids}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects[:1])
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions)
		s.Shell.SidebarShowBranch.Set(true)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(248, 780), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	app.Screenshot("sidebar/waiting")
	if says := app.Find("id:ws-activity-ws-0001").Text; says != "Waiting for 30 sessions" {
		t.Errorf("the line under the name says %q", says)
	}
	if !app.Exists("id:ws-branch-ws-0000") || app.Exists("id:ws-branch-ws-0001") {
		t.Error("the branch has to show while the workspace works and to leave the line to what it waits for")
	}
	name := func(id string) core.Size {
		return app.Find("id:ws-row-" + id + " >> text:Harbour at sunset").WindowFrame().Size
	}
	if works, waits := name("ws-0000"), name("ws-0001"); waits.Height != works.Height || waits.Width+30 < works.Width {
		t.Errorf("the name takes %v while the workspace waits and %v while it works", waits, works)
	}
}

func TestDesktopShortcutTitle(t *testing.T) {
	_, rows, sessions := seedSidebarBenchData(2, 1)
	rows[0].Title, rows[1].Title = "Harbor", "Beacon"
	sections := []state.SidebarSection{{Workspaces: rows}}
	list := shortcutSessions(sections, sessions)
	if len(list) != 2 || list[0].caption() != "Harbor · Session 0" || list[1].caption() != "Beacon · Session 0" {
		t.Fatalf("ambiguous session titles: %v", list)
	}
	sessions[1].Archived = true
	if got := shortcutSessions(sections, sessions)[0].caption(); got != "Session 0" {
		t.Errorf("unique title: %q", got)
	}
}

// Every conversation of a title that is in several workspaces says in which one it is, also one listed before the title came up in another.
func TestDesktopShortcutTitleInSeveralWorkspaces(t *testing.T) {
	_, rows, _ := seedSidebarBenchData(2, 1)
	rows[0].Title, rows[1].Title = "Harbor", "Beacon"
	var sessions []protocol.SessionSnapshot
	for i, ws := range []string{rows[0].ID, rows[0].ID, rows[1].ID} {
		sessions = append(sessions, protocol.SessionSnapshot{ID: fmt.Sprint(i), WorkspaceID: ws, Title: "Fix the tests"})
	}
	sessions = append(sessions, protocol.SessionSnapshot{ID: "3", WorkspaceID: rows[0].ID, Title: "Release"}, protocol.SessionSnapshot{ID: "4", WorkspaceID: rows[0].ID, Title: "Release"})
	var got []string
	for _, s := range shortcutSessions([]state.SidebarSection{{Workspaces: rows}}, sessions) {
		got = append(got, s.caption())
	}
	if want := []string{"Harbor · Fix the tests", "Harbor · Fix the tests", "Beacon · Fix the tests", "Release", "Release"}; !slices.Equal(got, want) {
		t.Errorf("captions %q, want %q", got, want)
	}
}

func TestDesktopSessionShortcuts(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(2, 6)
	for i := range sessions {
		sessions[i].Title = fmt.Sprintf("Review %d", i)
		sessions[i].Status = protocol.SessionStatusIdle
		sessions[i].UpdatedAt = sessions[0].UpdatedAt.Add(-time.Duration(i) * time.Minute)
	}
	sessions[0].Archived = true
	sessions[1].SideChatOf = sessions[2].ID
	sessions[2].ParentSessionID = sessions[3].ID
	sessions[6].Status = protocol.SessionStatusRunning
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects)
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions)
		s.SelectedWorkspaceID.Set(rows[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(310, 830), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	quick := func(i int) string { return "id:sidebar-quick-" + sessions[i].ID }
	if !app.Exists(quick(6)) || !app.Exists(quick(3)) || app.Exists(quick(7)) {
		t.Fatal("expected running and three recent sessions")
	}
	for _, i := range []int{0, 1, 2} {
		if app.Exists(quick(i)) {
			t.Fatalf("unexpected session %d", i)
		}
	}
	app.Press("id:sidebar-recent-more")
	app.Settle()
	if !app.Exists(quick(7)) {
		t.Fatal("show more did not reveal an older session")
	}
	app.Press("id:sidebar-recent-less")
	app.Settle()
	if app.Exists(quick(7)) || !app.Exists(quick(3)) {
		t.Fatal("show fewer must return to the first three")
	}
	app.Press(quick(6))
	app.Settle()
	app.Post(func() {
		if s.SelectedWorkspaceID.GetUntracked() != rows[1].ID || s.SelectedSessionID.GetUntracked() != sessions[6].ID {
			t.Error("did not open the session in its own workspace")
		}
		s.SidebarFilter.Set("Review")
	})
	app.Settle()
	if app.Exists(quick(6)) {
		t.Fatal("shortcuts duplicate search results")
	}
	app.Post(func() { s.SidebarFilter.Set(""); s.ShowArchived.Set(true) })
	app.Settle()
	if app.Exists(quick(6)) {
		t.Fatal("live shortcuts on archive page")
	}
}

func TestDesktopSessionActions(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(2, 2)
	sessions[0].Title = "Check the release"
	sessions[1].Title = "Review the export"
	sessions[2].Title = "Inspect the patch"
	sessions[3].Title = "Approve the migration"
	sessions[3].AttentionRequired = true
	sessions[3].AttentionReason = string(protocol.AttentionPermission)
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects)
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions)
		s.SelectedWorkspaceID.Set(rows[0].ID)
		s.SelectedSessionID.Set(sessions[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(342, 840), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	app.Find("id:sidebar-attention")
	app.Press("id:sidebar-quick-fold")
	app.Settle()
	if app.Exists("id:ws-row-ws-0000") || app.Exists("id:ws-row-ws-0001") {
		t.Fatal("expected both projects to fold")
	}
	app.Press("id:sidebar-quick-fold")
	app.Settle()
	app.Find("id:ws-row-ws-0001")
	const id = "se-0001-0"
	app.Hover("id:sidebar-quick-" + id)
	app.Settle()
	app.Press("id:sidebar-actions-" + id)
	app.Settle()
	app.Press("id:sidebar-pin-" + id)
	app.HoverOut()
	app.Settle()
	app.Find("id:sidebar-pinned")
	app.Screenshot("sidebar/priority")
	app.Press("id:sidebar-recent")
	app.Settle()
	app.Press("id:sidebar-toggle-conversations")
	app.Settle()
	if app.Exists("id:sidebar-pinned") || !app.Exists("id:ws-row-ws-0000") {
		t.Fatal("folding conversations should leave the projects visible")
	}
	app.Screenshot("sidebar/projects")
	app.Press("id:project-compose-proj-01")
	app.Settle()
	app.Post(func() {
		if s.SelectedWorkspaceID.GetUntracked() != rows[1].ID || s.SelectedSessionID.GetUntracked() != "" {
			t.Error("new draft opened outside the requested project")
		}
		s.OpenSession(sessions[0].ID)
	})
	app.Settle()
	app.Press("id:sidebar-toggle-conversations")
	app.Settle()
	if app.Exists("id:sidebar-quick-se-0000-1") {
		t.Fatal("the recent group must stay folded")
	}
	app.Find("id:sidebar-quick-" + id)
	app.RightClick("id:sidebar-quick-" + id)
	app.Settle()
	app.Press("id:sidebar-split-" + id)
	app.Settle()
	app.Post(func() {
		if s.SplitSessionID.GetUntracked() != id || s.SelectedSessionID.GetUntracked() != sessions[0].ID {
			t.Error("the other project's conversation must open beside the current one")
		}
	})
	app.Settle()
	app.Type("id:sidebar-filter", "Inspect")
	app.Settle()
	app.RightClick("id:sidebar-hit-" + id)
	app.Settle()
	app.Press("id:sidebar-pin-" + id)
	app.Settle()
	app.Press("id:sidebar-filter-clear")
	app.Settle()
	if app.Exists("id:sidebar-pinned") {
		t.Error("the pin removed from search survived in the sidebar")
	}
	if app.Exists("id:sidebar-compose") {
		t.Fatal("the workspace already has a new conversation button")
	}
	app.Post(func() { s.ActiveNav.Set(state.NavHome) })
	app.Settle()
	app.Press("id:sidebar-compose")
	app.Settle()
	app.Post(func() {
		if s.SelectedSessionID.GetUntracked() != "" || s.SelectedWorkspaceID.GetUntracked() != rows[0].ID {
			t.Error("new draft did not stay in its workspace")
		}
	})
	app.Settle()
}

func TestDesktopChooseProjectDraft(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(3, 1)
	rows[1].ProjectID = rows[0].ProjectID
	sessions[0].Title = "Update release notes"
	sessions[1].Title = "Review checkout"
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.UseWorkbench()
		st.Projects.Set(projects)
		st.Workspaces.Set(rows)
		st.Sessions.Set(sessions)
		st.SelectedWorkspaceID.Set(rows[2].ID)
		st.SelectedSessionID.Set(sessions[2].ID)
		st.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: st}}}
	}, nsgotest.Size(360, 820), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	app.Press("id:project-sessions-proj-00")
	app.Settle()
	app.Find("id:project-thread-se-0000-0")
	if app.Exists("id:project-thread-se-0002-0") {
		t.Fatal("unrelated checkout in project")
	}
	app.Screenshot("sidebar/threads")
	app.Press("id:project-thread-se-0001-0")
	app.Settle()
	app.Post(func() {
		if st.SelectedSessionID.GetUntracked() != sessions[1].ID {
			t.Error("project did not open session")
		}
		st.SelectedWorkspaceID.Set(rows[2].ID)
		st.SelectedSessionID.Set(sessions[2].ID)
	})
	app.Settle()
	app.Press("id:project-sessions-proj-00")
	app.Settle()
	app.Press("id:project-compose-proj-00")
	app.Settle()
	for _, name := range []string{"ws-0000", "ws-0001"} {
		if b := app.Find("id:project-draft-" + name).WindowFrame(); b.Origin.X < 0 || b.Origin.X+b.Size.Width > 360 {
			t.Fatalf("project menu outside the window: %+v", b)
		}
	}
	if app.Exists("id:project-draft-ws-0002") {
		t.Fatal("another project's checkout is offered")
	}
	app.Screenshot("sidebar/checkout")
	app.Press("id:project-draft-ws-0001")
	app.Settle()
	app.Post(func() {
		if st.SelectedWorkspaceID.GetUntracked() != rows[1].ID || st.SelectedSessionID.GetUntracked() != "" {
			t.Error("draft did not use the requested checkout")
		}
	})
	app.Settle()
}

func TestDesktopCheckoutIdentity(t *testing.T) {
	projects, rows, _ := seedSidebarBenchData(4, 0)
	projects[0].Name = "Release tools"
	for i := range rows {
		rows[i].ProjectID = projects[0].ID
		rows[i].Title, rows[i].Branch = "docs/reports", "docs/reports"
		rows[i].Cwd = []string{"/demo/docs", "/demo/reports", "/demo/docs", "/demo/release"}[i]
		rows[i].CheckoutStatus = nil
	}
	rows[3].Title = "Prepare release"
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Hosts.Set([]state.HostEntry{{ID: "local", Name: "Local"}, {ID: "build", Name: "Builder"}})
		s.Projects.Set(projects[:1])
		s.Workspaces.Set(rows)
		s.SelectedWorkspaceID.Set(rows[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		s.Shell.SidebarShowBranch.Set(false)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(316, 620), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	app.Screenshot("sidebar/identity")
	if app.Exists("id:ws-owner-ws-0000") || app.Exists("id:ws-identity-ws-0003") {
		t.Error("the active host belongs in the footer and a unique title needs no qualifier")
	}
	for i, want := range []string{"#0000", "reports", "#0002"} {
		if app.Find(fmt.Sprintf("id:ws-identity-ws-%04d", i)).Text != want {
			t.Errorf("duplicate checkout %d missing %q", i, want)
		}
	}
	app.Post(func() { s.Workspaces.Set(rows[:1]) })
	app.Settle()
	if app.Exists("id:ws-identity-ws-0000") {
		t.Error("stale qualifier after removing duplicates")
	}
}

// While the pointer rests on the list its conversations stay where they are, but they say what is true now, and one that is archived leaves instead of staying as a row that does nothing. The rows under a project do the same as the ones at the top.
func TestConversationsHoldStillAndStayTrue(t *testing.T) {
	t.Run("top", func(t *testing.T) { conversationsHoldStill(t, "sidebar-quick-") })
	t.Run("project", func(t *testing.T) { conversationsHoldStill(t, "project-thread-") })
}

func conversationsHoldStill(t *testing.T, row string) {
	projects, rows, sessions := seedSidebarBenchData(2, 3)
	rows[1].ProjectID = rows[0].ProjectID
	sessions = sessions[:3]
	for i, title := range []string{"First", "Second", "Third"} {
		sessions[i].Title = title
		sessions[i].Status = protocol.SessionStatusIdle
		sessions[i].UpdatedAt = sessions[0].UpdatedAt.Add(-time.Duration(i) * time.Minute)
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects)
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions)
		s.SelectedWorkspaceID.Set(rows[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(310, 830), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	if row == "project-thread-" {
		app.Press("id:project-sessions-proj-00")
		app.Settle()
	}
	conversation := func(i int) string { return "id:" + row + sessions[i].ID }
	top := func(i int) any { return app.Find(conversation(i)).WindowFrame().Origin.Y }
	app.Hover(conversation(1))
	app.Settle()
	second, third := top(1), top(2)
	app.Post(func() {
		if s.Shell.SidebarFrozen.GetUntracked() == nil {
			t.Error("the pointer does not hold the list")
		}
		list := slices.Clone(sessions)
		list[2].Title = "Third, renamed"
		list[2].Status = protocol.SessionStatusRunning
		list[2].UpdatedAt = list[0].UpdatedAt.Add(time.Hour)
		s.Sessions.Set(list)
	})
	app.Settle()
	if top(1) != second || top(2) != third {
		t.Errorf("the rows moved under the pointer: %v and %v, not %v and %v", top(1), top(2), second, third)
	}
	if !app.Exists(conversation(2) + " >> text:Third, renamed") {
		t.Error("a renamed conversation keeps its old name while the pointer is on the list")
	}
	// A change of a workspace builds the list anew. The new name takes as many lines as the old one, as a row of another height moves the ones below it.
	app.Post(func() {
		spaces := slices.Clone(rows)
		spaces[0].Title = "Workspace 0000 release branch"
		s.Workspaces.Set(spaces)
	})
	app.Settle()
	if top(1) != second || top(2) != third {
		t.Errorf("a change of the workspace moved the rows under the pointer: %v and %v, not %v and %v", top(1), top(2), second, third)
	}
	app.Post(func() {
		list := slices.Clone(s.Sessions.GetUntracked())
		list[0].Archived = true
		s.Sessions.Set(list)
	})
	app.Settle()
	app.Screenshot("sidebar/held-" + row + "rows")
	if app.Exists(conversation(0)) {
		t.Error("an archived conversation stays as a row that does nothing")
	}
	if row == "sidebar-quick-" {
		app.HoverOut()
		app.Settle()
		app.Find("id:sidebar-running")
	}
}

// TestGroupingTabsFit chooses each grouping in every language at an interface size of 16 points: the chosen tab says its whole name, the others show an icon, and all of them stay in the list's width.
func TestGroupingTabsFit(t *testing.T) {
	modes := []string{state.SidebarGroupProject, state.SidebarGroupStatus, state.SidebarGroupTimeline, state.SidebarGroupTopic}
	for _, language := range []string{"en", "ja", "zh-Hans"} {
		msgs := locales.In(language)
		titles := []string{msgs.BoardProject(), msgs.DaemonStatus(), msgs.InboxSnoozeTime(), msgs.TopicTitle()}
		projects, rows, sessions := seedSidebarBenchData(2, 5)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
			s.UseWorkbench()
			s.Projects.Set(projects)
			s.Workspaces.Set(rows)
			s.Sessions.Set(sessions)
			return dragdrop.Area{Children: []core.Node{View{App: s}}}
		}, nsgotest.Size(248, 780), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: language, FontScale: 16. / 14}), nsgotest.Storage(map[string]string{"kaji.language": fmt.Sprintf(`{"version":0,"value":%q}`, language), "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
		app.Settle()
		for i, chosen := range modes {
			app.Press("id:workbench-group-" + chosen)
			app.Settle()
			for _, mode := range modes {
				tab := app.Find("id:workbench-group-" + mode)
				row, button := tab.Parent.WindowFrame(), tab.WindowFrame()
				if button.Origin.X < row.Origin.X || button.Origin.X+button.Size.Width > row.Origin.X+row.Size.Width+.5 || row.Origin.X+row.Size.Width > 248 {
					t.Errorf("%s: with %s chosen the tab %s at %v leaves its row %v", language, chosen, mode, button, row)
				}
				if mode != chosen {
					if app.Exists("id:workbench-group-" + mode + " >> text:/./") {
						t.Errorf("%s: the tab %s says its name while %s is chosen", language, mode, chosen)
					}
					continue
				}
				// A name that is cut off fills its tab up to the padding of 4.
				text := app.Find("id:workbench-group-" + mode + " >> text:" + titles[i]).WindowFrame()
				if text.Origin.X < button.Origin.X+5 || text.Origin.X+text.Size.Width > button.Origin.X+button.Size.Width-5 {
					t.Errorf("%s: the name of %s at %v does not fit in its tab %v", language, mode, text, button)
				}
			}
		}
		app.Screenshot("sidebar/grouping-" + language)
	}
}
