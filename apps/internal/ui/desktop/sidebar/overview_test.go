package sidebar

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The overview's conversations stay under the pointer that rests on them: they say what is true now, one that is archived leaves, and what comes up meanwhile waits until the pointer leaves.
func TestOverviewHoldsStillAndStaysTrue(t *testing.T) {
	t.Run("running", func(t *testing.T) { overviewHoldsStill(t, "overview-running-", 0) })
	t.Run("recent", func(t *testing.T) { overviewHoldsStill(t, "overview-recent-", 3) })
}

// overviewHoldsStill rests the pointer on the second of the group's three rows, which begin at session first. The window has room for the whole list, as the focus scrolls a longer one to what it reaches.
func overviewHoldsStill(t *testing.T, row string, first int) {
	projects, rows, sessions := seedSidebarBenchData(2, 4)
	now := sessions[0].UpdatedAt
	for i, title := range []string{"Runs longest", "Runs", "Runs shortest", "Newest", "Older", "Oldest", "Comes up", "Asks"} {
		sessions[i].Title, sessions[i].Status, sessions[i].TurnStartedAt = title, protocol.SessionStatusIdle, nil
		sessions[i].UpdatedAt = now.Add(-time.Duration(i) * time.Minute)
		if i < 3 {
			began := now.Add(time.Duration(i-10) * time.Minute)
			sessions[i].Status, sessions[i].TurnStartedAt = protocol.SessionStatusRunning, &began
		}
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects)
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions[:6])
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(310, 1500), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	line := func(i int) string { return "id:" + row + sessions[first+i].ID }
	top := func(i int) any { return app.Find(line(i)).WindowFrame().Origin.Y }
	app.Hover(line(1))
	app.Settle()
	second, third := top(1), top(2)

	// The two groups trade a row, the last row of each would sort first, and a decision and a new conversation come up.
	app.Post(func() {
		list := slices.Clone(sessions)
		later, earlier := now.Add(time.Hour), now.Add(-time.Hour)
		list[1].Status, list[1].TurnStartedAt, list[1].UpdatedAt = protocol.SessionStatusIdle, nil, later
		list[2].Title, list[2].TurnStartedAt = "Runs shortest, renamed", &earlier
		list[4].Status, list[4].TurnStartedAt = protocol.SessionStatusRunning, &now
		list[5].Title, list[5].UpdatedAt = "Oldest, renamed", later
		list[6].UpdatedAt = later
		list[7].AttentionRequired, list[7].AttentionReason = true, protocol.AttentionPermission
		s.Sessions.Set(list)
	})
	app.Settle()
	still := func(when string) {
		t.Helper()
		for i, want := range []any{second, third} {
			if !app.Exists(line(i + 1)) {
				t.Errorf("%s, row %d left its group", when, i+1)
			} else if got := top(i + 1); got != want {
				t.Errorf("%s, row %d moved from %v to %v", when, i+1, want, got)
			}
		}
	}
	still("under the pointer")
	if !app.Exists(line(2) + " >> text:" + sessions[first+2].Title + ", renamed") {
		t.Error("a renamed conversation keeps its old name while the pointer is on the list")
	}
	app.Screenshot("overview/held-" + row + "rows")

	// The keyboard focus holds them as well, also when the pointer comes and goes.
	if !t.Failed() {
		app.Focus(line(1))
		app.HoverOut()
		app.Settle()
		still("with the focus")
		app.Hover(line(1))
		app.Settle()
		app.Focus("id:sidebar-new")
		app.Settle()
		still("under the pointer again")
	}

	app.Post(func() {
		list := slices.Clone(s.Sessions.GetUntracked())
		list[first].Archived = true
		s.Sessions.Set(list)
	})
	app.Settle()
	if app.Exists(line(0)) {
		t.Error("an archived conversation stays")
	}

	app.HoverOut()
	app.Settle()
	for _, id := range []string{"overview-recent-" + sessions[1].ID, "overview-running-" + sessions[4].ID, "overview-recent-" + sessions[6].ID, "overview-decision-" + rows[1].ID} {
		if !app.Exists("id:" + id) {
			t.Errorf("%s does not show once the pointer has left", id)
		}
	}
}

// A click does not hold the rows once the pointer has left, wherever in the overview it landed.
func TestOverviewLetsGoAfterAClick(t *testing.T) {
	for name, at := range map[string]string{"row": "id:overview-running-se-0000-0", "page": "id:nav-fleet", "menu": "id:nav-more"} {
		t.Run(name, func(t *testing.T) {
			projects, rows, sessions := seedSidebarBenchData(1, 2)
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				s.UseWorkbench()
				s.Projects.Set(projects)
				s.Workspaces.Set(rows)
				s.Sessions.Set(sessions)
				return dragdrop.Area{Children: []core.Node{View{App: s}}}
			}, nsgotest.Size(310, 830), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
			app.Settle()
			app.Hover(at)
			app.Press(at)
			app.Settle()
			if name == "menu" {
				app.Key("escape")
				app.Settle()
			}
			app.HoverOut()
			app.Settle()
			app.Post(func() {
				list := slices.Clone(sessions)
				list[1].Status, list[1].TurnStartedAt = protocol.SessionStatusRunning, &list[1].UpdatedAt
				s.Sessions.Set(list)
			})
			app.Settle()
			if !app.Exists("id:overview-running-" + sessions[1].ID) {
				t.Error("a conversation that started after the pointer left does not show in Running")
			}
		})
	}
}

// TestOverviewSaysWhatItWaitsFor reads the rows that wait as a screen reader does.
func TestOverviewSaysWhatItWaitsFor(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(2, 1)
	for i, reason := range []string{protocol.AttentionPermission, "question:one"} {
		sessions[i].Status, sessions[i].TurnStartedAt = protocol.SessionStatusIdle, nil
		sessions[i].AttentionRequired, sessions[i].AttentionReason, sessions[i].WorkspaceID = true, reason, rows[i].ID
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects)
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(310, 830), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Settle()
	for i, want := range []string{"Needs permission", "Has a question"} {
		if got := app.Find("id:overview-decision-" + rows[i].ID).Props.Hint; got != want {
			t.Errorf("row %d says %q, want %q", i, got, want)
		}
	}
	// Recent has failures beside finished work, which only the card tells apart.
	app.Post(func() {
		list := slices.Clone(sessions)
		list[0].AttentionReason = protocol.AttentionError
		list[1].AttentionReason = protocol.AttentionFinished
		s.Sessions.Set(list)
	})
	app.Settle()
	for i, want := range []string{"Failed", "Ready for review"} {
		if got := app.Find("id:overview-recent-" + sessions[i].ID).Props.Hint; got != want {
			t.Errorf("recent conversation %d says %q, want %q", i, got, want)
		}
	}
}

// A long title gives way to the time at the end of its row, which would be cut to dots otherwise.
func TestOverviewKeepsTheTimeOfALongTitle(t *testing.T) {
	projects, rows, sessions := seedSidebarBenchData(1, 2)
	began := time.Now().Add(-90 * time.Second)
	for i, title := range []string{"Short", "Follow the build log and report failures as long as the build runs"} {
		sessions[i].Title, sessions[i].Status, sessions[i].TurnStartedAt = title, protocol.SessionStatusRunning, &began
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set(projects)
		s.Workspaces.Set(rows)
		s.Sessions.Set(sessions[:2])
		return View{App: s}
	}, nsgotest.Size(310, 830), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	width := func(i int) any {
		return app.Find("id:overview-running-" + sessions[i].ID + " >> text:1m").Bounds().Size.Width
	}
	if short, long := width(0), width(1); short != long {
		t.Errorf("the time is %v wide beside a long title and %v beside a short one", long, short)
	}
}

// TestOverviewOpensTheChosenSessionOfAnotherHost presses one of two sessions that work in the same workspace of another computer.
func TestOverviewOpensTheChosenSessionOfAnotherHost(t *testing.T) {
	began := time.Now().Add(-time.Minute)
	space := protocol.Workspace{ID: "w", ProjectID: "kaji", Title: "Login"}
	session := func(id string, sequence int64) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: id, WorkspaceID: "w", Title: "Session " + id, Sequence: sequence, Status: protocol.SessionStatusRunning, TurnStartedAt: &began, UpdatedAt: began.Add(time.Duration(sequence) * time.Second)}
	}
	sessions := []protocol.SessionSnapshot{session("one", 1), session("two", 2)}
	for _, want := range []string{"one", "two"} {
		t.Run(want, func(t *testing.T) {
			r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
				s.UseWorkbench()
				return core.View{Style: core.Style{Width: core.Pt(310), Height: core.Pt(800)}, Children: []core.Node{dragdrop.Area{Children: []core.Node{View{App: s}}}}}
			}, fakehost.RealTime())
			r.Host.Always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Projects: []protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}}, Workspaces: []protocol.Workspace{space}, Sessions: sessions})
			r.Host.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{space})
			r.Post(func() {
				// Both lead to the one host of the test.
				hosts := r.State.Hosts.GetUntracked()
				build := hosts[slices.IndexFunc(hosts, func(h state.HostEntry) bool { return h.ID == r.State.ActiveHostID.GetUntracked() })]
				build.ID, build.Name = "build", "Build server"
				r.State.Hosts.Set(append(slices.Clone(hosts), build))
				r.State.RemoteSessions.Set(map[string]state.RemoteHost{"build": {ID: "build", Name: "Build server", ServerID: "build", Workspaces: []protocol.Workspace{space}, Sessions: sessions}})
			})
			r.WaitFor("id:overview-running-"+want, 5*time.Second)
			r.Press("id:overview-running-" + want)
			r.WaitUntil(10*time.Second, func() bool { return r.State.SelectedSessionID.GetUntracked() != "" })
			r.Settle()
			if got := r.State.SelectedSessionID.GetUntracked(); got != want {
				t.Errorf("the row of session %q opened %q", want, got)
			}
		})
	}
}

// TestAComputerOutOfReachIsOffline has a computer that does not answer in the list of machines, which has nothing to do with Tailscale.
func TestAComputerOutOfReachIsOffline(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Hosts.Set([]state.HostEntry{{ID: "mill", Name: "Mill", URL: "ws://127.0.0.1:2/ws"}})
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(310, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	if got := app.Find("id:overview-machine-status-mill").Text; got != "Offline" {
		t.Errorf("a computer out of reach reads %q", got)
	}
}
