//go:build !js

package pages

import (
	"bytes"
	"fmt"
	"log"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startSessions mounts the page on a phone that follows the sessions of its host and of one more.
func startSessions(t *testing.T, own, other []protocol.SessionSnapshot, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState) {
	t.Helper()
	return startSessionList(t, "", own, other, opts...)
}

func startSessionList(t *testing.T, workspace string, own, other []protocol.SessionSnapshot, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	var refused bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			if at := s.ConnStatus.Get(); at != "connected" {
				refused = refused || at == "error"
				cx.Untrack(func() { s.ConnStatus.Set("connected") })
			}
		})
		ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
		navigation.Mount(s)
		s.Workspaces.Set([]protocol.Workspace{{ID: "a", Title: "Demo"}})
		s.Sessions.Set(own)
		s.RemoteSessions.Set(map[string]state.RemoteHost{"studio": {ID: "studio", Name: "Studio", ServerID: "srv-studio", Status: state.RemoteOnline, Sessions: other}})
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneSessions(cx, s, workspace)}}
	}, append([]nsgotest.Option{nsgotest.Size(390, 844)}, opts...)...)
	// What needs the host goes and comes back as the connection fails, which must not happen in the middle of a press.
	app.WaitUntil(10*time.Second, func() bool { return refused })
	app.Settle()
	return app, s
}

func sessionsSample() (own, other []protocol.SessionSnapshot) {
	used := func(a *protocol.SessionSnapshot) { a.LastSequence, a.Title = 1, "Task of "+a.WorkspaceID }
	return []protocol.SessionSnapshot{controlTalk("a", 1, used, controlWorks), controlTalk("b", 2, used, controlAsks("ls")), controlTalk("c", 3, used)},
		[]protocol.SessionSnapshot{controlTalk("d", 4, used, controlDone(protocol.AttentionError)), controlTalk("e", 5, used, func(a *protocol.SessionSnapshot) { a.Archived = true })}
}

func TestWorkspaceHistoryStartsWithAVisibleFilter(t *testing.T) {
	for _, tag := range []string{"zh-Hans", "en", "ja"} {
		own, other := sessionsSample()
		for _, a := range [][]protocol.SessionSnapshot{own, other} {
			for i := range a {
				a[i].WorkspaceID = "a"
			}
		}
		app, _ := startSessionList(t, "a", append(own, other...), nil, nsgotest.Environment(core.Environment{Locale: tag, FontScale: 1.6}), nsgotest.Size(320, 640))
		all := app.Find("id:sessions-chips-all").WindowFrame()
		if all.Origin.X < 0 || all.Origin.X+all.Size.Width > 320 || all.Origin.X >= app.Find("id:sessions-chips-running").WindowFrame().Origin.X {
			t.Errorf("%s: the selected filter starts outside the visible leading edge: %+v", tag, all)
		}
	}
}

func TestWorkspaceHistoryWithoutSessions(t *testing.T) {
	app, s := startSessionList(t, "a", nil, nil)
	if app.Exists("id:sessions-chips") {
		t.Error("empty history has no rows to filter")
	}
	app.Press("id:sessions-start")
	app.Settle()
	if s.SelectedWorkspaceID.Get() != "a" || s.ActivePane.Get() != state.PaneChat {
		t.Fatal("the action did not open this workspace's conversation")
	}
	app.Post(func() { s.Workspaces.Set([]protocol.Workspace{{ID: "a", Archived: true}}) })
	app.Settle()
	if app.Exists("id:sessions-start") {
		t.Error("an archived workspace offers to start a session")
	}
}

func TestWorkspaceSessionsStayOnOneComputer(t *testing.T) {
	own, other := sessionsSample()
	own[1] = controlTalk("b", 2, func(a *protocol.SessionSnapshot) { a.WorkspaceID = "a"; a.Archived = true })
	other[0].WorkspaceID = "a"
	app, s := startSessionList(t, "a", own, other)
	app.Find("id:sessions-row-session-a")
	app.Find("id:sessions-row-session-b")
	if got := app.Find("id:sessions-chips-all").Props.Label; got != "All, 2" {
		t.Fatal(got)
	}
	if app.Exists("id:sessions-row-session-c") || app.Exists("id:sessions-row-session-d") {
		t.Fatal("another workspace or host leaked into history")
	}
	app.Press("id:sessions-chips-archived")
	app.Settle()
	app.Find("id:sessions-row-session-b")
	app.Press("id:workspace-files")
	app.Settle()
	if got := s.SelectedWorkspaceID.Get(); got != "a" {
		t.Fatalf("files opened %q", got)
	}
}

func TestSessionsPageFiltersAndCopies(t *testing.T) {
	app, _ := startSessions(t, func() []protocol.SessionSnapshot { a, _ := sessionsSample(); return a }(), func() []protocol.SessionSnapshot { _, b := sessionsSample(); return b }())
	row := func(id string) string { return "id:sessions-row-session-" + id }
	top := func(sel string) core.Points { return app.Find(sel).WindowFrame().Origin.Y }
	// What runs and what needs the user, each under its name, is all that shows at first.
	if label := app.Find("id:sessions-chips-active").Props.Label; label != "Active, 2" {
		t.Errorf("Active is labelled %q", label)
	}
	if app.Exists(row("c")) || app.Exists(row("d")) || app.Exists(row("e")) {
		t.Error("finished sessions show before anybody asks for them")
	}
	if a, b, c, d := top("id:sessions-group-running"), top(row("a")), top("id:sessions-group-needs-input"), top(row("b")); a >= b || b >= c || c >= d {
		t.Errorf("the groups stand at %v, %v, %v, %v", a, b, c, d)
	}
	for chip, want := range map[string]string{"running": "a", "needs-input": "b", "done": "c", "failed": "d", "archived": "e"} {
		tab := "id:sessions-chips-" + chip
		if label := app.Find(tab).Props.Label; label[len(label)-1] != '1' {
			t.Errorf("%s is labelled %q, want a count of 1", chip, label)
		}
		app.Press(tab)
		app.Settle()
		for _, id := range []string{"a", "b", "c", "d", "e"} {
			if got := app.Exists(row(id)); got != (id == want) {
				t.Errorf("under %s: %s shows = %v", chip, id, got)
			}
		}
		if app.Exists("id:sessions-group-" + chip) {
			t.Errorf("%s has a title besides its chip", chip)
		}
	}
	app.Press("id:sessions-chips-all")
	app.Settle()
	if label := app.Find("id:sessions-chips-all").Props.Label; label != "All, 5" {
		t.Errorf("All is labelled %q", label)
	}
	last := core.Points(0)
	for _, group := range []string{"running", "needs-input", "done", "failed", "archived"} {
		if y := top("id:sessions-group-" + group); y <= last {
			t.Errorf("%s stands at %v, after %v", group, y, last)
		} else {
			last = y
		}
	}
	if label := app.Find(row("d")).Props.Label; label[:len("Task of d, Failed · Studio, ")] != "Task of d, Failed · Studio, " {
		t.Errorf("a row of another host says %q", label)
	}
	app.Press("id:sessions-copy-session-d")
	app.Settle()
	if app.Clipboard != "session-d" {
		t.Errorf("copied %q", app.Clipboard)
	}
}

// The rows keep their places while the list is read further down.
func TestSessionsPageHoldsItsOrder(t *testing.T) {
	var own []protocol.SessionSnapshot
	for i := range 40 {
		own = append(own, controlTalk(fmt.Sprintf("%02d", i), 10+i))
	}
	app, s := startSessions(t, own, nil)
	app.Press("id:sessions-chips-all")
	app.Settle()
	y := func(id string) core.Points { return app.Find("id:sessions-row-session-" + id).WindowFrame().Origin.Y }
	app.ScrollTo("id:sessions-list", core.Point{Y: 200})
	before := y("04")
	next := append([]protocol.SessionSnapshot(nil), own...)
	next[30].UpdatedAt = time.Now()
	app.Post(func() { s.Sessions.Set(next) })
	app.Settle()
	if got := y("04"); got != before {
		t.Fatalf("the row moved from %v to %v", before, got)
	}
	app.ScrollTo("id:sessions-list", core.Point{})
	app.Advance(time.Second)
	if y("30") > y("00") {
		t.Fatal("back at the top the news should stand first")
	}
}

// A session that asks something while the list is read further down stays where it is, and joins its group once the list is let go.
func TestSessionsPageHoldsItsGroups(t *testing.T) {
	var own []protocol.SessionSnapshot
	for i := range 40 {
		own = append(own, controlTalk(fmt.Sprintf("%02d", i), 10+i, controlWorks))
	}
	app, s := startSessions(t, own, nil)
	y := func(id string) core.Points { return app.Find("id:sessions-row-session-" + id).WindowFrame().Origin.Y }
	app.ScrollTo("id:sessions-list", core.Point{Y: 200})
	before := y("05")
	next := append([]protocol.SessionSnapshot(nil), own...)
	next[4] = controlTalk("04", 14, controlAsks("ls"))
	app.Post(func() { s.Sessions.Set(next) })
	app.Settle()
	if got := y("05"); got != before || y("04") >= got {
		t.Fatalf("the row under it moved from %v to %v", before, got)
	}
	app.ScrollTo("id:sessions-list", core.Point{})
	app.Advance(time.Second)
	app.Press("id:sessions-chips-needs-input")
	app.Settle()
	if !app.Exists("id:sessions-row-session-04") || app.Exists("id:sessions-row-session-05") {
		t.Fatal("the session is not under what needs input")
	}
}

func TestSessionsPageFits(t *testing.T) {
	for _, tag := range []string{"en", "ja", "zh-Hans"} {
		for _, scale := range []float32{1, 1.6} {
			own, other := sessionsSample()
			own[0].Title = "Rewrite the way the daemon keeps every provider's turns across a restart"
			app, _ := startSessions(t, own, other, nsgotest.Environment(core.Environment{Locale: tag, FontScale: scale}), nsgotest.Size(320, 640))
			for _, id := range []string{"sessions-row-session-a", "sessions-copy-session-a"} {
				f := app.Find("id:" + id).WindowFrame()
				if f.Size.Width < 44 || f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320.5 {
					t.Errorf("%s at %v: %s is %+v", tag, scale, id, f)
				}
			}
			app.Screenshot(fmt.Sprintf("sessions-%s-%v", tag, scale))
		}
	}
}

// A session that ends under a finger stays where it is, and leaves the active ones when the finger is up, also further down the list.
func TestSessionsPageHoldsStillUnderAFinger(t *testing.T) {
	for _, down := range []core.Points{0, 200} {
		var own []protocol.SessionSnapshot
		for i := range 40 {
			own = append(own, controlTalk(fmt.Sprintf("%02d", i), 10+i, controlWorks))
		}
		app, s := startSessions(t, own, nil)
		y := func(id string) core.Points { return app.Find("id:sessions-row-session-" + id).WindowFrame().Origin.Y }
		if down > 0 {
			app.ScrollTo("id:sessions-list", core.Point{Y: down})
			app.Advance(time.Second)
		}
		before := y("05")
		finger := app.Touch("id:sessions-row-session-05", core.Point{X: 40, Y: 20})
		next := slices.Clone(own)
		// 03 is over, and the host has archived and forgotten 04.
		next[3] = controlTalk("03", 13)
		next = slices.Delete(next, 4, 5)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
		if got := y("05"); got != before {
			t.Errorf("scrolled by %v: the row under the finger moved from %v to %v", down, before, got)
		}
		finger.Cancel()
		app.Advance(time.Second)
		if app.Exists("id:sessions-row-session-03") || app.Exists("id:sessions-row-session-04") {
			t.Errorf("scrolled by %v: a session that is over stays among the active ones", down)
		}
	}
}

func TestWorkspaceHistoryKeepsTheWayBackFromAnEmptyFilter(t *testing.T) {
	own, _ := sessionsSample()
	app, s := startSessionList(t, "a", own[:1], nil)
	if app.Exists("id:sessions-chips") {
		t.Fatal("one state cannot narrow the list")
	}
	if app.Exists("id:sessions-group-running") {
		t.Fatal("a single group repeats the state above the row")
	}
	own[1].WorkspaceID = "a"
	app.Post(func() { s.Sessions.Set(own[:2]) })
	app.Settle()
	if app.Exists("id:sessions-chips-active") || app.Exists("id:sessions-chips-archived") {
		t.Fatal("history offered an identical or empty filter")
	}
	app.Find("id:sessions-group-running")
	app.Find("id:sessions-group-needs-input")
	app.Press("id:sessions-chips-needs-input")
	app.Settle()
	app.Post(func() { s.Sessions.Set(own[:1]) })
	app.Settle()
	app.Find("id:sessions-nothing")
	if app.Exists("id:sessions-start") {
		t.Fatal("an empty filter is not an empty workspace")
	}
	app.Press("id:sessions-chips-all")
	app.Settle()
	app.Find("id:sessions-row-session-a")
	if app.Exists("id:sessions-chips") {
		t.Fatal("obsolete filters stayed after returning to all")
	}
}

// TestSessionsPageRecyclesRowsWithoutChurn verifies that scrolling a large sessions list updates reactive TestIDFunc values in place with zero core.List reuse-churn warnings.
func TestSessionsPageRecyclesRowsWithoutChurn(t *testing.T) {
	var logBuf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldOut)

	own := make([]protocol.SessionSnapshot, 200)
	for i := range own {
		own[i] = controlTalk(fmt.Sprintf("%03d", i), 10+i, controlWorks)
	}
	app, _ := startSessions(t, own, nil)
	app.Find("id:sessions-row-session-000")
	app.Press("id:sessions-copy-session-000")
	app.Settle()
	if app.Clipboard != "session-000" {
		t.Fatalf("copied %q, want session-000", app.Clipboard)
	}

	for _, y := range []core.Points{600, 1800, 3600, 6000} {
		app.ScrollTo("id:sessions-list", core.Point{Y: y})
		app.Settle()
	}
	if out := logBuf.String(); strings.Contains(out, "while reusing") {
		t.Fatalf("unexpected reuse-churn warning in sessions-list: %q", out)
	}
}

// Every group has a place in the list, and what is blocked is not under "Needs input".
func TestSessionsPageHasAPlaceForEveryGroup(t *testing.T) {
	if len(state.SessionGroups) != sessionGroupCount {
		t.Fatalf("%d groups, %d places", len(state.SessionGroups), sessionGroupCount)
	}
	for i, g := range state.SessionGroups {
		if got := sessionGroupRank(g); got != i {
			t.Errorf("%s has place %d, want %d", g, got, i)
		}
	}
	app, _ := startSessions(t, []protocol.SessionSnapshot{controlTalk("a", 1, controlWorks), controlTalk("b", 2, controlNeedsYou)}, nil)
	for chip, want := range map[string]string{"active": "Active, 2", "needs-input": "Needs input", "blocked": "Blocked, 1"} {
		if got := app.Find("id:sessions-chips-" + chip).Props.Label; got != want {
			t.Errorf("%s reads %q, want %q", chip, got, want)
		}
	}
	app.Find("id:sessions-group-blocked")
	app.Press("id:sessions-chips-blocked")
	app.Settle()
	if !app.Exists("id:sessions-row-session-b") || app.Exists("id:sessions-row-session-a") {
		t.Error("Blocked does not show the blocked session alone")
	}
}
