//go:build !js

package pages

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func manyWorkspaces(n int, archived bool, at time.Time) ([]protocol.Workspace, []protocol.SessionSnapshot) {
	spaces, sessions := make([]protocol.Workspace, n), make([]protocol.SessionSnapshot, n)
	for i := range n {
		id, when := fmt.Sprintf("w%03d", i), at.Add(-time.Duration(i)*time.Minute)
		spaces[i] = protocol.Workspace{ID: id, Title: "Talk " + id, Branch: "feat/" + id, ProjectID: fmt.Sprintf("p%d", i%5), Archived: archived, CreatedAt: when, UpdatedAt: when}
		sessions[i] = protocol.SessionSnapshot{ID: "se-" + id, WorkspaceID: id, Title: "Task " + id, Provider: "claude", Status: protocol.SessionStatusIdle, Archived: archived, UpdatedAt: when}
	}
	return spaces, sessions
}

// mountedRows is how many of the workspaces' rows are built.
func mountedRows(app *nsgotest.App) int {
	seen := map[string]bool{}
	var walk func(v *nsgotest.View)
	walk = func(v *nsgotest.View) {
		if id, ok := strings.CutPrefix(v.Props.TestID, "control-row-workspace:"); ok && len(id) == 4 {
			seen[id] = true
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(app.Find("id:page"))
	return len(seen)
}

// startManyWorkspaces mounts the list while open is true.
func startManyWorkspaces(t testing.TB, spaces []protocol.Workspace, sessions []protocol.SessionSnapshot, archived bool) (*nsgotest.App, *state.AppState, *core.Signal[bool]) {
	var s *state.AppState
	var open *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		open = core.NewSignal(cx, false)
		var projects []protocol.Project
		for i := range 5 {
			projects = append(projects, protocol.Project{ID: fmt.Sprintf("p%d", i), Name: fmt.Sprintf("Project %d", i)})
		}
		s.Projects.Set(projects)
		s.Workspaces.Set(spaces)
		s.Sessions.Set(sessions)
		s.ShowArchived.Set(archived)
		navigation.Mount(s)
		navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabControl)
		return core.View{TestID: "page", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node { return PhoneControl(cx, s, nil) }}}}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	app.Settle()
	return app, s, open
}

func TestManyWorkspacesBuildOnlyTheRowsNearTheScreen(t *testing.T) {
	at := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	for _, archived := range []bool{false} {
		spaces, sessions := manyWorkspaces(300, archived, at)
		app, s, open := startManyWorkspaces(t, spaces, sessions, archived)
		app.Post(func() { open.Set(true) })
		app.Settle()
		if n := mountedRows(app); n == 0 || n > 60 {
			t.Errorf("archived=%v: %d of 300 rows are built", archived, n)
		}
		next := append([]protocol.Workspace(nil), spaces...)
		next[0].Title = "Renamed"
		app.Post(func() { s.Workspaces.Set(next) })
		app.Settle()
		if !app.Exists("id:control-row-workspace:w000 >> text:Renamed") {
			t.Errorf("archived=%v: the first row does not show its new name", archived)
		}
	}
}
