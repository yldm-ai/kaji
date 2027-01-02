//go:build !js

package pages

import (
	"cmp"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlRig is the Control tab on a phone whose host answers.
type controlRig struct {
	*nsgotest.App
	t    *testing.T
	s    *state.AppState
	conn string
}

// startControl mounts the tab with spaces, one session a workspace.
func startControl(t *testing.T, sessions []protocol.SessionSnapshot, opts ...nsgotest.Option) *controlRig {
	t.Helper()
	r := &controlRig{t: t, conn: "connected"}
	// A refused connection arrives whenever it likes and moves the rows, which then ignore a press for a moment, so this host takes the connection and never answers.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = silent.Close() })
	r.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://" + silent.Addr().String(), SkipFirstRun: true})
		r.s = s
		cx.Effect(func() {
			if s.ConnStatus.Get() != r.conn {
				cx.Untrack(func() { s.ConnStatus.Set(r.conn) })
			}
		})
		ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
		navigation.Mount(s)
		navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabControl)
		s.ServerInfo.Set(protocol.ServerInfoPayload{Access: &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceWrite}}})
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		r.put(sessions)
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneControl(cx, s, nil)}}
	}, append([]nsgotest.Option{nsgotest.Size(390, 844)}, opts...)...)
	// The app says that it is connecting before it dials, from a goroutine that may come late. That moves the rows as well, so the guard counts from after it.
	if err := silent.(*net.TCPListener).SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	dialed, err := silent.Accept()
	if err != nil {
		t.Fatal("the app never dialed its host:", err)
	}
	t.Cleanup(func() { _ = dialed.Close() })
	r.Settle()
	r.Advance(state.CardGuard)
	return r
}

// put has the host report sessions.
func (r *controlRig) put(sessions []protocol.SessionSnapshot) {
	var spaces []protocol.Workspace
	for _, a := range sessions {
		spaces = append(spaces, protocol.Workspace{ID: a.WorkspaceID, Title: "Talk " + a.WorkspaceID, ProjectID: "kaji"})
	}
	r.s.Workspaces.Set(spaces)
	r.s.Sessions.Set(slices.Clone(sessions))
}

func (r *controlRig) set(change func()) {
	change()
	r.Settle()
}

// order is the rows of the list from the top.
func (r *controlRig) order() []string {
	at := map[string]core.Points{}
	var walk func(v *nsgotest.View)
	walk = func(v *nsgotest.View) {
		// The list keeps the views of rows it does not show, without a size.
		if id, ok := strings.CutPrefix(v.Props.TestID, "control-row-workspace:"); ok {
			if f := v.WindowFrame(); f.Size.Height > 0 && f.Origin.Y < 844 {
				at[id] = f.Origin.Y
			}
			return
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(r.Find("id:control-threads"))
	return slices.SortedFunc(maps.Keys(at), func(a, b string) int { return cmp.Compare(at[a], at[b]) })
}

func (r *controlRig) wantOrder(what string, want ...string) {
	r.t.Helper()
	if got := r.order(); !slices.Equal(got, want) {
		r.t.Fatalf("%s: rows %v, want %v", what, got, want)
	}
}

// wantOpened fails unless the conversation on top is id's, "" for none.
func (r *controlRig) wantOpened(what, id string) {
	r.t.Helper()
	got := ""
	if top := navigation.Of(r.s.Shell).PhoneTop(); top.Page != "" {
		got = r.s.SelectedWorkspaceID.Get()
	}
	if got != id {
		r.t.Fatalf("%s: opened %q, want %q", what, got, id)
	}
}

// wantCounts fails unless the filters by status show want, and their numbers add up to that of all.
func (r *controlRig) wantCounts(what string, want map[string]string) {
	r.t.Helper()
	sum, all := 0, 0
	for id, n := range want {
		label := r.Find("id:control-chips-" + id).Props.Label
		if !strings.HasSuffix(label, ", "+n) {
			r.t.Errorf("%s: chip %s reads %q, want %s", what, id, label, n)
		}
		got, _ := strconv.Atoi(label[strings.LastIndex(label, " ")+1:])
		if id == "all" {
			all = got
		} else {
			sum += got
		}
	}
	if sum != all {
		r.t.Errorf("%s: the statuses add up to %d of %d", what, sum, all)
	}
}

func controlTalk(id string, minutes int, change ...func(*protocol.SessionSnapshot)) protocol.SessionSnapshot {
	a := protocol.SessionSnapshot{ID: "session-" + id, WorkspaceID: id, Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 1, LastAssistantText: "All of it is in place now. The rest follows.", UpdatedAt: time.Now().Add(-time.Duration(minutes) * time.Minute)}
	for _, c := range change {
		c(&a)
	}
	return a
}

func controlAsks(command string) func(*protocol.SessionSnapshot) {
	return func(a *protocol.SessionSnapshot) {
		a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "ask-" + a.WorkspaceID, SessionID: a.ID, ToolName: "Bash", Command: command, CreatedAt: a.UpdatedAt}}
	}
}

var controlLong = strings.Repeat("echo one two three four five six seven\n", 14)

func controlWorks(a *protocol.SessionSnapshot) {
	a.Status, a.ActiveTurnID = protocol.SessionStatusRunning, "turn"
}

func controlDone(reason string) func(*protocol.SessionSnapshot) {
	return func(a *protocol.SessionSnapshot) {
		at := a.UpdatedAt
		a.AttentionRequired, a.AttentionReason, a.AttentionTimestamp = true, reason, &at
		if reason == protocol.AttentionError {
			a.Status, a.LastError = protocol.SessionStatusError, "The build ran out of space"
		}
	}
}

// controlNeedsYou stops the session with what it needs, which puts its row first and deals no card.
func controlNeedsYou(a *protocol.SessionSnapshot) {
	a.Progress = &protocol.SessionProgress{Needs: []protocol.SessionNeed{{Kind: protocol.NeedDecision, Text: "Deploy now?", Since: a.UpdatedAt}}}
}

func TestControlHoldsItsOrderUnderAFinger(t *testing.T) {
	sessions := []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks), controlTalk("b", 20, controlWorks), controlTalk("c", 30, controlWorks)}
	r := startControl(t, sessions)
	r.wantOrder("at first", "a", "b", "c")

	// c needing input would take the first place, which the finger is on.
	at := r.Find("id:control-row-workspace:a").WindowFrame()
	finger := r.Touch("id:control-row-workspace:a", core.Point{X: at.Size.Width / 2, Y: at.Size.Height / 2})
	news := slices.Clone(sessions)
	news[2] = controlTalk("c", 0, controlNeedsYou)
	r.set(func() { r.put(news) })
	r.wantOrder("with a finger on the list", "a", "b", "c")
	finger.Lift()
	r.wantOpened("a tap opens the row it was on", "a")
	r.Advance(time.Second)
	r.wantOrder("once the finger is up", "c", "a", "b")
}

func TestControlHoldsItsOrderJustAfterAScroll(t *testing.T) {
	var sessions []protocol.SessionSnapshot
	for i := range 20 {
		sessions = append(sessions, controlTalk(string(rune('a'+i)), 10+i, controlWorks))
	}
	r := startControl(t, sessions)
	before := r.order()
	r.DragScroll("id:control-list", core.Point{Y: 300}, 0)
	r.DragScroll("id:control-list", core.Point{}, 0)
	news := slices.Clone(sessions)
	news[2] = controlTalk("c", 0, controlNeedsYou)
	r.set(func() { r.put(news) })
	r.Advance(400 * time.Millisecond)
	r.wantOrder("back at the top, about to tap", before...)
	r.Advance(time.Second)
	if got := r.order(); got[0] != "c" {
		t.Fatalf("a moment later: rows %v, want c first", got)
	}
}

func TestControlRowThatMovedTakesNoTap(t *testing.T) {
	sessions := []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks), controlTalk("b", 20, controlWorks)}
	r := startControl(t, sessions)
	news := slices.Clone(sessions)
	news[1] = controlTalk("b", 0, controlNeedsYou)
	r.set(func() { r.put(news) })
	r.wantOrder("after b asked for input", "b", "a")
	r.Press("id:control-row-workspace:b")
	r.wantOpened("right after the rows changed places", "")
	r.Advance(state.CardGuard)
	r.Press("id:control-row-workspace:b")
	r.wantOpened("a moment later", "b")
}

func TestControlHoldsItsOrderWhileRead(t *testing.T) {
	var sessions []protocol.SessionSnapshot
	for i := range 20 {
		sessions = append(sessions, controlTalk(string(rune('a'+i)), 10+i, controlWorks))
	}
	r := startControl(t, sessions)
	r.ScrollTo("id:control-list", core.Point{Y: 300})
	before := r.order()
	news := slices.Clone(sessions)
	news[15] = controlTalk("p", 0, controlNeedsYou)
	r.set(func() { r.put(news) })
	r.Advance(time.Second)
	if got := r.order(); !slices.Equal(got, before) {
		t.Fatalf("the list moved while it was read: %v", got)
	}
	r.ScrollTo("id:control-list", core.Point{})
	r.Advance(time.Second)
	if got := r.order(); got[0] != "p" {
		t.Fatalf("back at the top the news should stand first: %v", got)
	}
}

func TestControlDeck(t *testing.T) {
	// What is too long to answer from the deck opens from it, which is where a tap shows here without a host that takes answers.
	one, two := controlTalk("a", 10, controlAsks(controlLong)), controlTalk("b", 5, controlAsks(controlLong))
	r := startControl(t, []protocol.SessionSnapshot{one, two, controlTalk("c", 30, controlWorks)})
	first, second := "id:control-card-"+r.s.Control.Deck.Get()[0].Key, "id:control-card-"+r.s.Control.Deck.Get()[1].Key
	if !r.Exists(first) || r.Exists(second) {
		t.Fatal("the deck should show the oldest request alone")
	}
	r.wantOrder("what the deck asks is not a row too", "c")

	r.Press("id:control-deck-next")
	r.Settle()
	if r.Exists(first) || !r.Exists(second) {
		t.Fatal("the next request did not come")
	}
	r.Press("id:request-view")
	r.wantOpened("a tap meant for the card before the one that has just come", "")
	r.Advance(time.Second)
	r.Pan(second, core.Point{X: -60}, core.Point{X: -160})
	r.Advance(time.Second)
	if !r.Exists(first) || r.Exists(second) {
		t.Fatal("swiping to the left should go on to the next, and round to the first")
	}
	r.Pan(first, core.Point{X: 60}, core.Point{X: 200})
	r.Advance(time.Second)
	if !r.Exists(first) {
		t.Fatal("nothing lies to the right")
	}
}

// A bot that waits for an answer: its card opens the session that asks wherever it is tapped, and an answer opens nothing.
func TestControlCardOpensTheSessionThatAsks(t *testing.T) {
	other := controlTalk("a", 1)
	asks := controlTalk("a", 10, func(a *protocol.SessionSnapshot) {
		a.ID = "session-bot"
		a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "ask", SessionID: a.ID, CreatedAt: a.UpdatedAt, Questions: []protocol.SessionQuestionItem{{Question: "Which database should the bot use?", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "Postgres"}}}}}}
	})
	start := func() (*controlRig, string) {
		r := startControl(t, []protocol.SessionSnapshot{asks})
		r.set(func() { r.s.Sessions.Set([]protocol.SessionSnapshot{other, asks}) })
		r.Advance(state.CardGuard)
		return r, "id:control-card-" + r.s.Control.Deck.Get()[0].Key
	}
	for _, part := range []string{"text:Which database should the bot use?", "id:request-head"} {
		r, card := start()
		r.Press(card + " >> " + part)
		r.wantOpened("a tap on "+part, "a")
		if got := r.s.SelectedSessionID.Get(); got != asks.ID {
			t.Errorf("a tap on %s opened the session %q, want %q", part, got, asks.ID)
		}
	}
	// The space between the parts belongs to the card too.
	r, card := start()
	r.PressAt(card+" >> id:request-card", core.Point{X: 6, Y: 6})
	r.wantOpened("a tap on the edge of the card", "a")
	r, card = start()
	r.Press(card + " >> id:request-option-0")
	r.wantOpened("an answer", "")
}

func TestControlStackedCardThatMovedTakesNoTap(t *testing.T) {
	one, two := controlTalk("a", 10, controlAsks(controlLong)), controlTalk("b", 5, controlAsks(controlLong))
	r := startControl(t, []protocol.SessionSnapshot{one, two})
	r.set(func() { r.s.Control.Filter.Set(state.ControlWaiting) })
	r.Advance(time.Second)
	deck := r.s.Control.Deck.Get()
	if !r.Exists("id:control-card-"+deck[0].Key) || !r.Exists("id:control-card-"+deck[1].Key) {
		t.Fatal("under Waiting every request should show")
	}
	// The first is answered elsewhere, and the second takes its place.
	r.set(func() { r.put([]protocol.SessionSnapshot{controlTalk("a", 10), two}) })
	r.Press("id:request-view")
	r.wantOpened("a card that has just moved up", "")
	r.Advance(state.CardGuard)
	r.Press("id:request-view")
	r.wantOpened("the same card a moment later", "b")
}

func TestControlTitleStaysWhole(t *testing.T) {
	for _, tag := range []string{"en", "ja", "zh-Hans"} {
		r := startControl(t, nil, nsgotest.Environment(core.Environment{Locale: tag}), nsgotest.Size(320, 640))
		title := func() float32 { return float32(r.Find("id:control-room-surface >> role:header").Bounds().Size.Width) }
		short := title()
		r.set(func() {
			r.s.Hosts.Set([]state.HostEntry{{ID: r.s.ActiveHostID.Get(), Name: "The computer in the study upstairs"}})
		})
		if got := title(); got != short {
			t.Errorf("%s: the title is %v wide beside a long name, %v beside a short one", tag, got, short)
		}
		if f := r.Find("id:open-settings").WindowFrame(); f.Origin.X+f.Size.Width > 320 {
			t.Errorf("%s: the header leaves the screen", tag)
		}
		// Text that is too long shrinks to no less than half before it is cut.
		wide := startControl(t, nil, nsgotest.Environment(core.Environment{Locale: tag}), nsgotest.Size(700, 640))
		if whole := float32(wide.Find("id:control-room-surface >> role:header").Bounds().Size.Width); short < whole/2 {
			t.Errorf("%s: the title has %v for its %v, so it is cut", tag, short, whole)
		}
	}
}

// The header counts the computers that answer on the widest phones, however many actions stand beside it, and leads to the list of them. Where the title leaves less room, the number stands alone.
func TestControlCountsTheComputers(t *testing.T) {
	for _, width := range []core.Points{320, 390, 402, 430} {
		r := startControl(t, nil, nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Size(width, 800))
		r.set(func() {
			r.s.RemoteSessions.Set(map[string]state.RemoteHost{
				"studio": {ID: "studio", Name: "Studio", ServerID: "kaji-studio", Hub: true},
				"attic":  {ID: "attic", Name: "Attic", ServerID: "kaji-attic", Hub: true, Status: state.RemoteOffline},
			})
		})
		want := "2 online"
		if width < 430 {
			want = "2"
		}
		if !r.Exists("id:home-host >> text:" + want) {
			t.Errorf("%v wide: the header does not say %q", width, want)
		}
		if f := r.Find("id:open-settings").WindowFrame(); f.Origin.X+f.Size.Width > width {
			t.Errorf("%v wide: the header leaves the screen", width)
		}
		r.Press("id:home-host")
		if tab := core.Untracked(r.s.Scope, navigation.Of(r.s.Shell).MobileTab); tab != navigation.MobileTabHosts {
			t.Errorf("%v wide: the header leads to %s", width, tab)
		}
	}
}

// Beside a page the number stands under the title.
func TestControlCountsTheComputersInANarrowColumn(t *testing.T) {
	place := func(columns bool, width core.Points) (title, host core.Bounds) {
		t.Helper()
		r := startControl(t, nil, nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Size(width, 800))
		r.set(func() { navigation.Of(r.s.Shell).PhoneColumns.Set(columns) })
		return r.Find("id:control-room-surface >> role:header").WindowFrame(), r.Find("id:home-host").WindowFrame()
	}
	title, host := place(true, 320)
	if host.Origin.Y < title.Origin.Y+title.Size.Height-1 || host.Origin.X != title.Origin.X {
		t.Errorf("the computers stand at %v, the title at %v", host, title)
	}
	if title, host := place(false, 390); host.Origin.X < title.Origin.X+title.Size.Width {
		t.Errorf("a phone's header has the computers at %v and the title at %v", host, title)
	}
}

func TestControlCardThatArrivesLeavesRowsUntapped(t *testing.T) {
	quiet := []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks), controlTalk("b", 20, controlWorks)}
	r := startControl(t, quiet)
	r.set(func() { r.put([]protocol.SessionSnapshot{quiet[0], controlTalk("b", 0, controlAsks("go test ./..."))}) })
	r.Press("id:control-row-workspace:a")
	r.wantOpened("a card has just pushed the rows down", "")
	card := "id:control-card-" + r.s.Control.Deck.Get()[0].Key
	if y := r.Find(card).WindowFrame().Origin.Y; y < 40 {
		t.Fatalf("the new card stands at %v, above what shows", y)
	}
	r.Advance(state.CardGuard)
	r.Press("id:control-row-workspace:a")
	r.wantOpened("a moment later", "a")
}

func TestActivityDefaultsToRunningAndNeedsInput(t *testing.T) {
	sessions := []protocol.SessionSnapshot{
		controlTalk("done", 1),
		controlTalk("new", 2, controlDone(protocol.AttentionFinished)),
		controlTalk("failed", 3, controlDone(protocol.AttentionError)),
		controlTalk("work", 10, controlWorks),
		controlTalk("ask", 20, controlNeedsYou),
		controlTalk("need", 30, func(a *protocol.SessionSnapshot) {
			a.Progress = &protocol.SessionProgress{Needs: []protocol.SessionNeed{{Kind: protocol.NeedDecision, Text: "Deploy now?", Since: a.UpdatedAt}}}
		}),
		controlTalk("paused", 35, func(a *protocol.SessionSnapshot) { a.Goal = &protocol.SessionGoal{Status: protocol.GoalPaused} }),
		controlTalk("old", 60, func(a *protocol.SessionSnapshot) { a.Archived = true }),
	}
	for tag, wantLabel := range map[string]string{"en": "Active, 3", "zh-Hans": "活跃, 3", "ja": "アクティブ, 3"} {
		r := startControl(t, sessions, nsgotest.Environment(core.Environment{Locale: tag}))
		chip := r.Find("id:control-chips-active")
		if !chip.Props.Selected || chip.Props.Label != wantLabel {
			t.Fatalf("%s: active chip selected=%v label=%q, want true %q", tag, chip.Props.Selected, chip.Props.Label, wantLabel)
		}
		r.wantOrder(tag+" active", "need", "ask", "work")
		if r.Exists("id:control-row-workspace:done") || r.Exists("id:control-row-workspace:new") || r.Exists("id:control-row-workspace:failed") || r.Exists("id:control-row-workspace:paused") || r.Exists("id:control-row-archived:session-old") {
			t.Fatalf("%s: default Active filter included done, paused, failed or archived rows", tag)
		}
		r.Press("id:control-chips-all")
		r.Settle()
		r.Find("id:control-row-workspace:done")
		r.Find("id:control-row-workspace:paused")
		r.Find("id:control-row-workspace:failed")
		r.Find("id:control-row-archived:session-old")
	}

	// When only finished rows exist, Active shows empty and remains selectable after switching to All.
	quiet := startControl(t, []protocol.SessionSnapshot{controlTalk("done", 5)})
	quiet.Find("id:control-nothing")
	if quiet.Exists("id:control-strip") {
		t.Fatal("empty Active view with finished work should not show the new-user compose strip")
	}
	quiet.Press("id:control-chips-all")
	quiet.Settle()
	quiet.Find("id:control-row-workspace:done")
	if !quiet.Enabled("id:control-chips-active") {
		t.Fatal("Active chip should stay selectable when count is 0")
	}
}

func TestActivityWithOnlyArchivedResults(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("past", 8, func(a *protocol.SessionSnapshot) { a.Archived = true })})
	r.Press("id:control-open-archive")
	r.Settle()
	r.Find("id:control-row-archived:session-past")
}

func TestControlQuietAndBusy(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20, controlWorks)})
	r.wantCounts("a quiet page", map[string]string{"all": "2", "running": "1", "waiting": "0", "done": "1", "failed": "0", "archived": "0"})
	r.set(func() {
		r.put([]protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20, controlWorks), controlTalk("c", 1, controlDone(protocol.AttentionError))})
	})
	r.wantCounts("with a failure", map[string]string{"all": "3", "running": "1", "waiting": "0", "done": "1", "failed": "1", "archived": "0"})
	if r.Enabled("id:control-chips-waiting") || r.Exists("id:control-chips-snoozed") || r.Exists("id:control-chips-queued") {
		t.Error("a status nothing has cannot be chosen, and what nothing is put away under does not show")
	}
	r.Press("id:control-chips-running")
	r.Settle()
	r.wantOrder("under Running", "b")
	r.Press("id:control-search")
	r.Settle()
	r.Find("id:control-search-field")
	if r.Exists("id:control-chips") {
		t.Fatal("the search stands where the filters do")
	}
	r.wantOrder("before anything is typed", r.order()...)
}

// Each row keeps its host, time and session ID while omitting redundant status words (such as Running and generic Working), and still announces its status for assistive technology.
func TestControlRowsSayTheirStatus(t *testing.T) {
	put := func(a *protocol.SessionSnapshot) { a.Archived = true }
	sessions := []protocol.SessionSnapshot{
		controlTalk("a", 10), controlTalk("b", 20, controlWorks), controlTalk("c", 30, controlDone(protocol.AttentionError)),
		controlTalk("d", 40, func(a *protocol.SessionSnapshot) {
			a.Progress = &protocol.SessionProgress{Needs: []protocol.SessionNeed{{Kind: protocol.NeedDecision, Text: "Approve release?", Since: a.UpdatedAt}}}
		}),
	}
	for i := range controlArchived + 5 {
		sessions = append(sessions, controlTalk(fmt.Sprintf("old-%02d", i), i, put))
	}
	r := startControl(t, sessions)
	r.set(func() {
		r.s.Hosts.Set([]state.HostEntry{{ID: r.s.ActiveHostID.Get(), Name: "Studio"}})
		r.s.RemoteSessions.Set(map[string]state.RemoteHost{"mini": {ID: "mini", Name: "Mini", Workspaces: []protocol.Workspace{{ID: "m", Title: "Talk m"}}, Sessions: []protocol.SessionSnapshot{controlTalk("m", 50, controlWorks)}}})
	})
	r.Press("id:control-chips-all")
	r.Settle()
	r.wantCounts("at first", map[string]string{"all": "40", "running": "2", "waiting": "0", "blocked": "1", "done": "1", "failed": "1", "archived": "35"})
	for row, check := range map[string]struct {
		spoken []string
		shown  []string
		hidden []string
	}{
		"workspace:a":             {spoken: []string{"Done", "Studio", "session-a"}, shown: []string{"Studio", "session-a"}, hidden: []string{"Done"}},
		"workspace:b":             {spoken: []string{"Running", "Studio", "session-b"}, shown: []string{"Studio", "session-b"}, hidden: []string{"Running", "Working"}},
		"workspace:c":             {spoken: []string{"Failed", "Studio", "session-c"}, shown: []string{"Studio", "session-c"}, hidden: []string{"Failed"}},
		"workspace:d":             {spoken: []string{"Blocked", "Studio", "session-d"}, shown: []string{"Blocked", "Studio", "session-d"}},
		"workspace:mini:m":        {spoken: []string{"Running", "Mini", "session-m"}, shown: []string{"Mini", "session-m"}, hidden: []string{"Running", "Working"}},
		"archived:session-old-00": {spoken: []string{"Archived", "Studio", "session-old-00"}, shown: []string{"Archived", "Studio", "session-old-00"}},
	} {
		label := r.Find("id:control-row-" + row).Props.Label
		for _, w := range check.spoken {
			if !strings.Contains(label, w) {
				t.Errorf("row %s reads %q, want %q", row, label, w)
			}
		}
		for _, w := range check.shown {
			if !r.Exists("id:control-status-" + row + " >> text:" + w) {
				t.Errorf("row %s does not show %q in its status line", row, w)
			}
		}
		for _, w := range check.hidden {
			if r.Exists("id:control-row-" + row + " >> text:" + w) {
				t.Errorf("row %s unexpectedly shows redundant %q", row, w)
			}
		}
	}
	if got := r.Find("id:control-archive-more").Props.Label; !strings.HasSuffix(got, " 5") {
		t.Fatalf("the list offers %q, want all but %d archived sessions", got, controlArchived)
	}
	r.Press("id:control-chips-archived")
	r.Settle()
	r.wantOrder("under Archived no other")
	if r.Exists("id:control-status-archived:session-old-00 >> text:Archived") {
		t.Fatal("archived filter repeats Archived on every row")
	}
	r.Press("id:control-archive-more")
	r.Settle()
	if r.Exists("id:control-archive-more") {
		t.Fatal("archived sessions are left out after Show more")
	}
	r.Press("id:control-row-archived:session-old-01")
	r.wantOpened("an archived session", "old-01")
}

// Running rows in Activity keep their host, time and specific tool activity without repeating Running or generic Working; deck cards omit Needs input.
func TestActivityOmitsRedundantRunningAndWorkingLabels(t *testing.T) {
	now := time.Now()
	ask := controlTalk("ask", 5, controlAsks("go test ./..."))
	idleWork := controlTalk("work", 10, controlWorks)
	idleWork.UpdatedAt = now.Add(-10 * time.Minute)
	toolWork := controlTalk("tool", 15, controlWorks)
	toolWork.UpdatedAt = now.Add(-15 * time.Minute)
	r := startControl(t, []protocol.SessionSnapshot{ask, idleWork, toolWork})
	r.set(func() {
		r.s.Hosts.Set([]state.HostEntry{{ID: r.s.ActiveHostID.Get(), Name: "Studio"}})
		r.s.TimelineSignal("session-tool").Set([]protocol.TimelineRow{{
			Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}},
		}})
	})
	deckKey := r.s.Control.Deck.Get()[0].Key
	if r.Exists("id:control-status-" + deckKey + " >> text:Needs input") {
		t.Fatal("deck card repeats Needs input")
	}
	if !r.Exists("id:control-status-" + deckKey + " >> text:Studio") {
		t.Fatal("deck card lost its host")
	}
	for _, id := range []string{"workspace:work", "workspace:tool"} {
		if r.Exists("id:control-status-" + id + " >> text:Running") {
			t.Errorf("%s repeats Running in status line", id)
		}
		if r.Exists("id:control-row-" + id + " >> text:Working") {
			t.Errorf("%s shows redundant Working", id)
		}
		if !r.Exists("id:control-status-" + id + " >> text:Studio") {
			t.Errorf("%s lost its host", id)
		}
	}
	if r.Exists("id:control-row-workspace:work >> text:Running") {
		t.Error("workspace:work repeats Running")
	}
	wantTime := fmt.Sprintf("%d:%02d", idleWork.UpdatedAt.Local().Hour(), idleWork.UpdatedAt.Local().Minute())
	if !r.Exists("id:control-row-workspace:work >> text:" + wantTime) {
		t.Errorf("running row lost its time %q", wantTime)
	}
	if !r.Exists("id:control-row-workspace:tool >> text:Running go test ./...") {
		t.Error("running row lost its specific tool activity")
	}
}

func TestControlWhileTheHostIsAway(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlAsks("go test ./...")), controlTalk("b", 20, controlWorks), controlTalk("c", 30, controlDone(protocol.AttentionError))})
	r.conn = "disconnected"
	r.set(func() { r.s.ConnStatus.Set("disconnected") })
	r.Advance(time.Second)
	if got := r.Find("id:control-row-workspace:b").Props.Label; strings.Contains(got, "Offline") {
		t.Fatalf("a connection lost this moment counts as offline: %q", got)
	}
	r.FastForward(20 * time.Second)
	if len(r.s.Control.Deck.Get()) != 0 || r.Exists("id:request-allow") {
		t.Fatal("nothing can be answered while the host is away")
	}
	// The rows keep the last known status, and say that the host is away.
	r.wantCounts("while the host is away", map[string]string{"all": "3", "running": "1", "waiting": "1", "done": "0", "failed": "1", "archived": "0"})
	if got := r.Find("id:control-row-workspace:b").Props.Label; !strings.Contains(got, "Running") || !strings.Contains(got, "Offline") {
		t.Fatalf("the row says %q", got)
	}
	// A message written now waits on the phone, and has a filter of its own.
	r.set(func() {
		r.s.Outbox.Enqueue(r.s.ActiveHostID.Get(), state.OutboxEntry{ID: "m1", SessionID: "session-b", WorkspaceID: "b", Text: "Look at the size of the build"})
	})
	r.Press("id:control-chips-queued")
	r.Settle()
	r.wantOrder("under To send", "b")
	r.Press("id:control-chips-all")
	r.Settle()
	r.Advance(state.CardGuard)
	if got := r.order(); !slices.Contains(got, "a") {
		t.Fatalf("what waits should be a row: %v", got)
	}
	if r.Exists("id:control-act-workspace:c") || r.Exists("id:control-stop-workspace:b") {
		t.Fatal("nothing can be tried again or stopped while the host is away")
	}
	r.Press("id:control-row-workspace:b")
	r.wantOpened("what the phone has can still be read", "b")
}

// What ran as the host went away stays under Running with it, so that the numbers go on to add up.
func TestControlCountsStayWhileTheHostIsAway(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20, controlWorks), controlTalk("c", 30, controlDone(protocol.AttentionError))})
	for _, conn := range []string{"connected", "error", "connected"} {
		r.conn = conn
		r.set(func() { r.s.ConnStatus.Set(conn) })
		r.wantCounts("with the host "+conn, map[string]string{"all": "3", "running": "1", "waiting": "0", "done": "1", "failed": "1", "archived": "0"})
	}
	r.Press("id:control-chips-running")
	r.Settle()
	r.wantOrder("under Running", "b")
}

// A message for a computer the phone does not show waits as visibly as one for the computer it shows.
func TestControlShowsWhatWaitsForAnotherHost(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10)})
	r.set(func() {
		r.s.RemoteSessions.Set(map[string]state.RemoteHost{"mini": {ID: "mini", Name: "Mini", Status: state.RemoteOffline, Workspaces: []protocol.Workspace{{ID: "m", Title: "Talk m"}}, Sessions: []protocol.SessionSnapshot{controlTalk("m", 20)}}})
		r.s.Outbox.Enqueue("mini", state.OutboxEntry{ID: "m1", SessionID: "session-m", Text: "Look at the size of the build"})
	})
	r.Press("id:control-chips-queued")
	r.Settle()
	r.wantOrder("under To send", "mini:m")
}

// A row of another computer names its project as one of this computer does, beside the name of the computer.
func TestControlRowsOfAnotherHostNameTheirProject(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10)})
	r.set(func() {
		r.s.RemoteSessions.Set(map[string]state.RemoteHost{"mini": {ID: "mini", Name: "Mini", Status: state.RemoteOnline, Projects: []protocol.Project{{ID: "shop", Name: "Shop front"}},
			Workspaces: []protocol.Workspace{{ID: "m", ProjectID: "shop", Title: "Talk m"}}, Sessions: []protocol.SessionSnapshot{controlTalk("m", 20, controlWorks)}}})
	})
	r.WaitFor("id:control-row-workspace:mini:m >> text:Shop front", 5*time.Second)
	r.WaitFor("id:control-row-workspace:mini:m >> text:Mini", 5*time.Second)
}

func TestControlTabAgainScrollsToTheTop(t *testing.T) {
	var sessions []protocol.SessionSnapshot
	for i := range 20 {
		sessions = append(sessions, controlTalk(string(rune('a'+i)), 10+i, controlWorks))
	}
	r := startControl(t, sessions)
	r.Advance(time.Second)
	r.ScrollTo("id:control-list", core.Point{Y: 400})
	r.set(func() { navigation.Of(r.s.Shell).SelectMobileTab(navigation.MobileTabControl) })
	r.Advance(time.Second)
	if y := r.Find("id:control-list").Offset.Y; y > 1 {
		t.Fatalf("the list stands at %v after its tab was chosen again", y)
	}
}

func TestControlSwipeAndMenu(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10), controlTalk("b", 20, controlWorks)})
	r.LongPress("id:control-row-workspace:b")
	r.Advance(time.Second)
	for id, want := range map[string]bool{"open": true, "pin": true, "later": true, "stop": true, "done": false, "read": false} {
		if got := r.Exists("id:control-menu-" + id + "-workspace:b"); got != want {
			t.Errorf("the menu of work that goes on offers %s = %v, want %v", id, got, want)
		}
	}
	r.Press("id:control-menu-open-workspace:b")
	r.wantOpened("Open", "b")
	r.set(func() { navigation.Of(r.s.Shell).SelectMobileTab(navigation.MobileTabControl) })
	r.Press("id:control-chips-all")
	r.Advance(time.Second)
	r.SwipeAction("id:control-row-workspace:a", "control-snooze-workspace:a")
	r.Advance(time.Second)
	if !r.Exists("id:ws-snooze-1h-a") {
		t.Fatal("Later does not ask until when")
	}
}

// A swipe past half of a row is Done, which Undo takes back. What nothing takes back, as stopping work, waits for a tap.
func TestControlFullSwipe(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlDone(protocol.AttentionFinished)), controlTalk("b", 20, controlWorks)})
	r.Press("id:control-chips-all")
	r.Advance(state.CardGuard)
	// Without a host, Stop says so with an error toast queued behind the sentinel.
	r.set(func() {
		r.s.Toasts.Limit = 1
		r.s.Toasts.Show(ui.ToastContent{Title: "mark", Duration: -1})
	})
	waiting := func() (n int) {
		r.set(func() { n = r.s.Toasts.Waiting() })
		return n
	}
	var stopped int
	swipe := func(id string, by core.Points) {
		before := waiting()
		r.Pan("id:control-row-workspace:"+id, core.Point{X: -40}, core.Point{X: -by})
		r.Advance(time.Second)
		stopped = waiting() - before
	}
	swipe("a", 160)
	if r.s.Shell.IsCompleted("a") {
		t.Fatal("a short swipe is Done")
	}
	swipe("b", 300)
	if stopped != 0 {
		t.Fatal("a full swipe stops the work")
	}
	beforeStop := waiting()
	r.Press("id:control-stop-workspace:b")
	if n := waiting() - beforeStop; n != 1 {
		t.Fatalf("Stop behind the row shows %d toasts, want one", n)
	}
	swipe("a", 300)
	if !r.s.Shell.IsCompleted("a") {
		t.Fatal("a full swipe is not Done")
	}
	r.set(func() { r.s.Shell.UndoLast() })
	if r.s.Shell.IsCompleted("a") {
		t.Fatal("Undo does not take Done back")
	}
}

func TestControlRefreshEnds(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10)})
	r.PullToRefresh("id:control-list")
	r.Advance(time.Second)
	if r.Find("id:control-list").Scroll.Refreshing {
		t.Fatal("the refresh never ends")
	}
}

func TestControlFits(t *testing.T) {
	long := "Rewrite the way the daemon keeps every provider's turns across a restart"
	for _, tag := range []string{"en", "ja", "zh-Hans"} {
		for _, scale := range []float32{1, 1.6} {
			r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlAsks("go test ./...")), controlTalk("b", 9, controlAsks("ls")), controlTalk("c", 1, controlNeedsYou), controlTalk("d", 3, controlWorks)},
				nsgotest.Environment(core.Environment{Locale: tag, FontScale: scale}), nsgotest.Size(320, 640))
			r.set(func() {
				spaces := slices.Clone(r.s.Workspaces.Get())
				for i := range spaces {
					spaces[i].Title = long
				}
				r.s.Workspaces.Set(spaces)
			})
			// The host's refusal can arrive late and deal the card again: measure it once it has slid in.
			r.WaitUntil(3*time.Second, func() bool {
				r.Advance(300 * time.Millisecond)
				return r.Find("id:request-allow").WindowFrame().Origin.X < 320
			})
			for _, id := range []string{"control-search", "open-settings", "home-host", "control-chips-active", "control-chips-all", "control-deck-next", "request-allow", "request-deny", "control-row-workspace:c", "control-row-workspace:d"} {
				f := r.Find("id:" + id).WindowFrame()
				if f.Size.Width < 44 || f.Size.Height < 44 {
					t.Errorf("%s at %v: %s is %vx%v", tag, scale, id, f.Size.Width, f.Size.Height)
				}
				if id != "control-chips-all" && (f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320.5) {
					t.Errorf("%s at %v: %s leaves the screen, %v wide at %v", tag, scale, id, f.Size.Width, f.Origin.X)
				}
			}
		}
	}
}

func TestControlMovedAndFront(t *testing.T) {
	rows := func(keys ...string) (out []state.ControlRow) {
		for _, k := range keys {
			out = append(out, state.ControlRow{Key: k})
		}
		return out
	}
	deck := func(keys ...string) (out []state.ControlRequest) {
		for _, k := range keys {
			out = append(out, state.ControlRequest{Key: k})
		}
		return out
	}
	if got := controlMoved(controlView{Rows: rows("a", "b", "c")}, controlView{Rows: rows("a", "c", "b")}); !slices.Equal(got, []string{"c", "b"}) {
		t.Errorf("moved = %v", got)
	}
	if got := controlMoved(controlView{Rows: rows("a")}, controlView{Rows: rows("a"), Deck: deck("x"), Front: "x"}); !slices.Equal(got, []string{"a"}) {
		t.Errorf("a card above moves every row, got %v", got)
	}
	if got := controlMoved(controlView{Rows: rows("a")}, controlView{Rows: rows("a"), Alerts: []state.AutomationAlert{{}}}); !slices.Equal(got, []string{"a"}) {
		t.Errorf("an alert above moves every row, got %v", got)
	}
	last := controlView{Deck: deck("x", "y", "z"), Front: "y"}
	for _, c := range []struct {
		deck []state.ControlRequest
		at   string
		want string
	}{{deck("x", "y", "z"), "", "y"}, {deck("x", "y", "z"), "x", "x"}, {deck("x", "z"), "", "z"}, {deck("x"), "", "x"}, {nil, "x", ""}} {
		if got := controlFront(last, c.deck, c.at); got != c.want {
			t.Errorf("front of %d cards = %q, want %q", len(c.deck), got, c.want)
		}
	}
}

func TestControlFirstSentence(t *testing.T) {
	for text, want := range map[string]string{
		"Both tests pass. I also cleaned up.": "Both tests pass.",
		"Done. The page now loads in 0.4 s.":  "Done. The page now loads in 0.4 s.",
		"v1.2 is out now! See it.":            "v1.2 is out now!",
		"用例都通过了。还差文档。":                        "用例都通过了。",
		"no end at all":                       "no end at all",
	} {
		if got := controlFirstSentence(text); got != want {
			t.Errorf("first sentence of %q = %q, want %q", text, got, want)
		}
	}
}

func TestControlWhenAndDoing(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 41, 0, 0, time.Local)
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		for _, c := range []struct {
			at   time.Time
			want string
		}{
			{now.Add(-3 * time.Minute), "9:38"}, {now.Add(-10 * time.Hour), "Yesterday"}, {now.AddDate(0, 0, -3), "Sun"}, {time.Time{}, ""},
		} {
			if got := controlWhen(cx, c.at, now); got != c.want {
				t.Errorf("when of %v = %q, want %q", c.at, got, c.want)
			}
		}
		if got := controlWhen(cx, now.AddDate(0, 0, -20), now); !strings.Contains(got, "3") {
			t.Errorf("an older day = %q", got)
		}
		call := func(d protocol.ToolCallDetail) []protocol.TimelineRow {
			return []protocol.TimelineRow{{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, Detail: &d}}}
		}
		if got := controlDoing(cx, call(protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}), true); !strings.Contains(got, "go test ./...") {
			t.Errorf("doing = %q", got)
		}
		if got := controlDoing(cx, call(protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: `C:\src\relay\session.go`}), true); !strings.Contains(got, "session.go") || strings.Contains(got, "relay") {
			t.Errorf("doing = %q", got)
		}
		if got := controlDoing(cx, nil, true); got != "" {
			t.Errorf("doing nothing known = %q", got)
		}
		return core.Group{}
	})
}

// A mission's lead answers its host in JSON, which the row never shows.
func TestControlMissionSaysWhatItsLeadDecided(t *testing.T) {
	for _, c := range []struct {
		name string
		m    protocol.StudioMission
		want string
	}{
		{"a new round", protocol.StudioMission{Phase: "review", StrategyUsed: true, Strategy: &protocol.StudioStrategy{Action: "propose", Reason: "Search is slow", Brief: "Index the notes"}}, "Index the notes"},
		{"only a reason", protocol.StudioMission{Phase: "review", StrategyUsed: true, Strategy: &protocol.StudioStrategy{Action: "hold", Reason: "Search is slow"}}, "Search is slow"},
		{"the round it led to", protocol.StudioMission{Phase: "review", StrategyUsed: true, NextCycle: "next", Strategy: &protocol.StudioStrategy{Action: "propose", Brief: "Index the notes"}}, ""},
		{"another answer", protocol.StudioMission{Phase: "building"}, ""},
	} {
		r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 5)})
		item := protocol.BotItem{ID: "m", Title: "Notes", Status: protocol.BotItemInProgress, Studio: &c.m}
		var got, phase string
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			row := state.ControlRow{Owner: state.ControlMission, Kind: state.AttentionIdle, Mission: item, Session: protocol.SessionSnapshot{LastAssistantText: "```json\n{\"action\":\"propose\",\"brief\":\"Index"}}
			got = controlRowState{cx: cx, controlPage: &controlPage{app: r.s}, row: func() state.ControlRow { return row }}.preview()
			phase = companydata.StudioPhase(cx, item)
			return core.Group{}
		})
		if strings.Contains(got, "{") || got == "" || !strings.Contains(got, c.want) || c.want == "" && got != phase {
			t.Errorf("%s: the row says %q", c.name, got)
		}
	}
}

// What the user pastes or types with a capital finds the same as in small letters.
func TestActivitySearchTakesCapitals(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{
		controlTalk("a", 10, func(a *protocol.SessionSnapshot) { a.LastUserText = "Look at the Parser" }),
		controlTalk("b", 20, func(a *protocol.SessionSnapshot) { a.LastUserText = "Über die Preise" }),
	})
	r.Press("id:control-search")
	r.Settle()
	for query, want := range map[string]string{"parser": "a", "Parser": "a", "über": "b", "Über": "b"} {
		r.Clear("id:control-search-field")
		r.Type("id:control-search-field", query)
		r.Settle()
		if got := r.order(); len(got) != 1 || got[0] != want {
			t.Errorf("%q finds %v, want %s", query, got, want)
		}
	}
}

func TestControlRowStillRespondsAfterABriefReconnect(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)})
	const row = "id:control-row-workspace:a"
	before := r.Find(row).WindowFrame()
	r.conn = "connecting"
	r.set(func() { r.s.ConnStatus.Set(r.conn) })
	if r.Exists("id:phone-offline") || r.Find(row).WindowFrame() != before {
		t.Fatal("the row moved during a short reconnect")
	}
	r.conn = "connected"
	r.set(func() { r.s.ConnStatus.Set(r.conn) })
	r.Press(row)
	r.wantOpened("after reconnecting without moving the row", "a")
}

// Minimizing the phone app, losing the connection in the background for an hour, and reopening does not flash Offline or Connecting or strip the decision deck while the connection comes back; if the host genuinely stays unreachable, it falls back to Connecting and then Offline.
func TestControlMinimizeReopenNoOfflineOrConnectingFlash(t *testing.T) {
	r := startControl(t, []protocol.SessionSnapshot{
		controlTalk("a", 10, controlAsks("go test ./...")),
		controlTalk("b", 20, controlWorks),
	})
	wantCalm := func(phase string) {
		t.Helper()
		if r.Exists("id:phone-offline") {
			t.Fatalf("%s: offline bar flashed", phase)
		}
		if got := r.Find("id:home-host").Props.Label; strings.Contains(got, "Offline") || strings.Contains(got, "Connecting") {
			t.Fatalf("%s: host badge flashed %q", phase, got)
		}
		if !r.Exists("id:request-allow") {
			t.Fatalf("%s: decision deck disappeared", phase)
		}
	}
	wantCalm("connected")

	// Minimize and lose the socket in the background for an hour.
	r.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	r.Settle()
	r.conn = "disconnected"
	r.set(func() { r.s.ConnStatus.Set(r.conn) })
	r.FastForward(time.Hour)
	wantCalm("minimized for an hour")

	// Reopen and reconnect within silentGrace: no flash at any point.
	r.SetEnvironment(core.Environment{})
	r.Settle()
	wantCalm("just reopened while still disconnected")
	r.conn = "connecting"
	r.set(func() { r.s.ConnStatus.Set(r.conn) })
	wantCalm("reconnecting after reopen")
	r.conn = "connected"
	r.set(func() { r.s.ConnStatus.Set(r.conn) })
	wantCalm("reconnected")

	// Minimize again, lose the socket, reopen, and leave the host unreachable: falls back cleanly to Connecting after silentGrace and Offline after regainGrace.
	r.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	r.Settle()
	r.conn = "disconnected"
	r.set(func() { r.s.ConnStatus.Set(r.conn) })
	r.FastForward(time.Hour)
	r.SetEnvironment(core.Environment{})
	r.Settle()
	wantCalm("second reopen before silentGrace")

	r.FastForward(5 * time.Second)
	if r.Exists("id:phone-offline") {
		t.Fatal("offline bar appeared before regainGrace")
	}
	if got := r.Find("id:home-host").Props.Label; !strings.Contains(got, "Connecting") {
		t.Fatalf("after silentGrace: host badge says %q, want Connecting", got)
	}

	r.FastForward(15 * time.Second)
	if !r.Exists("id:phone-offline") {
		t.Fatal("offline bar missing after regainGrace")
	}
	if r.Exists("id:request-allow") {
		t.Fatal("decision deck stayed mounted once offline")
	}
}

// A new conversation that could not be made has no session, and waits for the user on the page as it opens.
func TestActivityOpensWithAConversationThatCouldNotBeMade(t *testing.T) {
	book := `{"version":0,"value":{"Records":[{"Key":"lost","HostID":"here","ProjectID":"kaji","ProjectName":"kaji","Text":"Fix the login","Failed":true,"Error":"no space"}]}}`
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("a", 10, func(a *protocol.SessionSnapshot) { a.Status = protocol.SessionStatusRunning })}, nsgotest.Storage(map[string]string{"kaji.home.dispatch": book}))
	r.set(func() { r.s.ActiveHostID.Set("here") })
	if got := r.s.Control.Filter.GetUntracked(); got != state.ControlActive {
		t.Fatalf("the page opens with %q", got)
	}
	r.WaitFor("id:control-task-lost", 3*time.Second)
	counts := r.s.Control.Counts()
	if counts[state.ControlActive] != 2 || counts[state.ControlFailed] != 1 || counts[state.ControlAll] != 2 {
		t.Errorf("counts = %v", counts)
	}
}

// Reproduces Evan's ghost waiting-input screenshot: an idle bot home session (se-e1a532ef) with no pending questions must yield Waiting input 0, and a container-ID host name must resolve to the readable host name.
func TestGhostBotHomeNotShownAsWaitingInput(t *testing.T) {
	yesterday := time.Now().Add(-25 * time.Hour)
	ghost := protocol.SessionSnapshot{
		ID:           "se-e1a532ef",
		WorkspaceID:  "ws-kaji",
		Title:        "Kaji (@kaji)",
		Provider:     "claude",
		Status:       protocol.SessionStatusIdle,
		LastSequence: 0,
		Labels:       map[string]string{"kaji.bot_handle": "kaji", "kaji.bot_role": "home"},
		CreatedAt:    yesterday,
		UpdatedAt:    yesterday.Add(time.Second),
	}
	r := startControl(t, nil)
	r.set(func() {
		r.s.Hosts.Set([]state.HostEntry{
			{ID: r.s.ActiveHostID.Get(), Name: "Control"},
			{ID: "mbp", Name: "842f574b78da", URL: "ws://macbook-pro.local:6767/ws"},
		})
		r.s.RemoteSessions.Set(map[string]state.RemoteHost{
			"mbp": {
				ID:         "mbp",
				Name:       "842f574b78da",
				ServerID:   "srv-mbp",
				Status:     state.RemoteOnline,
				Workspaces: []protocol.Workspace{{ID: "ws-kaji", Title: "Kaji (@kaji)"}},
				Sessions:   []protocol.SessionSnapshot{ghost},
			},
		})
	})
	counts := r.s.Control.Counts()
	if counts[state.ControlWaiting] != 0 || counts[state.ControlActive] != 0 || r.s.Control.Waiting() != 0 {
		t.Fatalf("ghost bot home counted as waiting/active: counts=%v waiting=%d", counts, r.s.Control.Waiting())
	}
	if r.Enabled("id:control-chips-waiting") {
		t.Fatal("Needs input chip should be disabled when only ghost bot home exists")
	}
	r.Press("id:control-chips-all")
	r.Settle()
	statusSel := "id:control-status-workspace:mbp:ws-kaji"
	if !r.Exists(statusSel+" >> text:macbook-pro.local") || r.Exists(statusSel+" >> text:842f574b78da") {
		t.Fatalf("row host should resolve container ID to readable host, got status label %q", r.Find(statusSel).Props.Label)
	}
}

// The ID of a session starts with the name of its computer. The line names the computer already, so it draws only the rest of the ID, and the name has its room.
func TestRowShowsTheSessionIDWithoutItsComputer(t *testing.T) {
	const host, id = "Design studio in the attic", "design-studio-in-the-attic-se-0a1b2c3d"
	r := startControl(t, []protocol.SessionSnapshot{controlTalk("long", 5, func(a *protocol.SessionSnapshot) { a.ID = id })})
	r.set(func() {
		r.s.Hosts.Set([]state.HostEntry{{ID: r.s.ActiveHostID.Get(), Name: host}})
	})
	r.Press("id:control-chips-all")
	r.Settle()
	line := "id:control-status-workspace:long"
	if !r.Exists(line+" >> text:se-0a1b2c3d") || r.Exists(line+" >> text:"+id) {
		t.Error("the line does not show the ID without the name of its computer")
	}
	if !r.Exists(line + " >> text:" + host) {
		t.Errorf("the line does not show the host %q", host)
	}
	if label := r.Find("id:control-row-workspace:long").Props.Label; !strings.Contains(label, id) {
		t.Errorf("the row reads %q, want the full ID %q", label, id)
	}
}

// Waiting cards and rows must show the plain question or task title, readable host, and age—never only a hash/session ID as the main body—and tapping opens the conversation.
func TestWaitingCardsShowPlainQuestionHostAgeAndOpenConversation(t *testing.T) {
	askedAt := time.Now().Add(-15 * time.Minute)
	deckSession := controlTalk("deck", 15, func(a *protocol.SessionSnapshot) {
		a.ID = "se-deck01"
		a.LastAssistantText = ""
		a.PendingQuestions = []protocol.SessionQuestionRequest{{
			ID:        "q-deck",
			SessionID: a.ID,
			CreatedAt: askedAt,
			Questions: []protocol.SessionQuestionItem{{
				Question: "**Should we ship** the hotfix now?",
				Options:  []protocol.SessionQuestionOption{{Label: "Yes"}, {Label: "Wait"}},
			}},
		}}
	})
	needSession := controlTalk("need", 25, func(a *protocol.SessionSnapshot) {
		a.ID = "se-need02"
		a.LastAssistantText = ""
		a.LastUserText = ""
		a.Progress = &protocol.SessionProgress{
			Needs: []protocol.SessionNeed{{
				Kind:  protocol.NeedDecision,
				Text:  "Choose **staging** or production rollout",
				Since: time.Now().Add(-25 * time.Hour),
			}},
		}
	})
	r := startControl(t, []protocol.SessionSnapshot{deckSession, needSession})
	r.set(func() {
		r.s.Hosts.Set([]state.HostEntry{{ID: r.s.ActiveHostID.Get(), Name: "842f574b78da", URL: "ws://macbook-pro.local:6767/ws"}})
	})
	r.Advance(state.CardGuard)

	// 1. Deck card: shows plain question (without markdown stars), readable host, age, and tap opens conversation.
	deck := r.s.Control.Deck.Get()
	if len(deck) != 1 {
		t.Fatalf("deck length = %d, want 1", len(deck))
	}
	cardSel := "id:control-card-" + deck[0].Key
	if !r.Exists(cardSel + " >> text:Should we ship the hotfix now?") {
		t.Fatal("deck waiting card missing plain question text")
	}
	if !r.Exists(cardSel+" >> text:macbook-pro.local") || r.Exists(cardSel+" >> text:842f574b78da") {
		t.Fatal("deck waiting card did not show readable host name")
	}
	wantDeckAge := controlWhen(r.s.Scope, askedAt, r.s.Scope.Now())
	if wantDeckAge == "" || !r.Exists(cardSel+" >> text:"+wantDeckAge) {
		t.Fatalf("deck waiting card missing age %q", wantDeckAge)
	}

	// 2. Waiting thread row (Progress.Needs, no LastAssistantText): shows plain need text, readable host, and age.
	rowSel := "id:control-row-workspace:need"
	row := r.Find(rowSel)
	if !r.Exists(rowSel + " >> text:Choose staging or production rollout") {
		t.Fatalf("waiting thread row missing plain need text, label=%q", row.Props.Label)
	}
	if !r.Exists(rowSel+" >> text:macbook-pro.local") || r.Exists(rowSel+" >> text:842f574b78da") {
		t.Fatalf("waiting thread row did not show readable host name, label=%q", row.Props.Label)
	}
	if !strings.Contains(row.Props.Label, "Choose staging or production rollout") {
		t.Fatalf("waiting thread row accessible label missing plain need text: %q", row.Props.Label)
	}

	// Tapping waiting thread row opens its conversation.
	r.Press("id:control-row-workspace:need")
	r.wantOpened("tapping waiting thread row", "need")
	if got := r.s.SelectedSessionID.Get(); got != needSession.ID {
		t.Fatalf("opened session = %q, want %q", got, needSession.ID)
	}

	// Tapping deck waiting card opens its conversation.
	r.Press(cardSel + " >> text:Should we ship the hotfix now?")
	r.wantOpened("tapping deck waiting card", "deck")
	if got := r.s.SelectedSessionID.Get(); got != deckSession.ID {
		t.Fatalf("opened session = %q, want %q", got, deckSession.ID)
	}
}
