//go:build !js

package sidebar

import (
	"fmt"
	"testing"
	"time"

	_ "github.com/nsgo-dev/nsgo" // Link the on-device test host.
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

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
	}, nsgotest.Size(248, 780), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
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
	}, nsgotest.Size(248, 780), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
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
