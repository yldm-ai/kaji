package sidebar

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A card tells what a conversation asks for, what went wrong, what it works on or what it said last, and where, in the list of all tasks and in the overview.
func TestAConversationCardSaysWhatGoesOn(t *testing.T) {
	now := time.Now()
	began := now.Add(-12 * time.Minute)
	projects := []protocol.Project{{ID: "shop", Name: "shop-web"}}
	spaces := []protocol.Workspace{{ID: "w", ProjectID: "shop", Title: "checkout", Branch: "feat/checkout", UpdatedAt: now, CheckoutStatus: &protocol.CheckoutStatus{Additions: 214, Deletions: 38}}}
	session := func(id, title string, change func(*protocol.SessionSnapshot)) protocol.SessionSnapshot {
		s := protocol.SessionSnapshot{ID: id, WorkspaceID: "w", Provider: "claude", Title: title, Status: protocol.SessionStatusIdle, UpdatedAt: now, LastUserText: "asked by " + id, LastAssistantText: "said by " + id}
		change(&s)
		return s
	}
	sessions := []protocol.SessionSnapshot{
		session("asks", "One step checkout", func(s *protocol.SessionSnapshot) {
			s.AttentionRequired, s.AttentionReason = true, protocol.AttentionPermission
			s.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "r", SessionID: s.ID, ToolName: "Bash", Command: "make *all*", CreatedAt: now}}
		}),
		session("failed", "Export as PDF", func(s *protocol.SessionSnapshot) {
			s.Status, s.AttentionRequired, s.AttentionReason, s.LastError = protocol.SessionStatusError, true, protocol.AttentionError, "the stream ended"
		}),
		session("works", "Two displays", func(s *protocol.SessionSnapshot) {
			s.Status, s.ActiveTurnID, s.TurnStartedAt, s.Activity = protocol.SessionStatusRunning, "t", &began, protocol.ActivityTesting
		}),
		session("rests", "Release notes", func(s *protocol.SessionSnapshot) { s.LastAssistantText = "Sorted by **module**.\n\nThree are open." }),
	}
	cards := map[string]map[string][]string{
		"true": {
			"sidebar-quick-asks":   {"Needs permission", "One step checkout", "make *all*", "shop-web · feat/checkout", "+214", "-38"},
			"sidebar-quick-failed": {"Failed", "Export as PDF", "the stream ended"},
			"sidebar-quick-works":  {"Two displays", "asked by works", "12m"},
			"sidebar-quick-rests":  {"Release notes", "Sorted by module. Three are open."},
		},
		"false": {
			"overview-decision-w":    {"Needs permission", "One step checkout", "make *all*", "shop-web · feat/checkout"},
			"overview-running-works": {"Two displays", "asked by works", "12m"},
			"overview-recent-rests":  {"Release notes", "Sorted by module. Three are open."},
		},
	}
	for tasks, want := range cards {
		t.Run("tasks "+tasks, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				s.UseWorkbench()
				began = cx.Now().Add(-12 * time.Minute)
				s.Projects.Set(projects)
				s.Workspaces.Set(spaces)
				s.Sessions.Set(sessions)
				return dragdrop.Area{Children: []core.Node{View{App: s}}}
			}, nsgotest.Size(316, 1200), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":` + tasks + `}`}))
			app.Settle()
			for id, texts := range want {
				if !app.Exists("id:" + id) {
					t.Errorf("there is no card %s", id)
					continue
				}
				for _, text := range texts {
					if !app.Exists("id:" + id + " >> text:" + strconv.Quote(text)) {
						t.Errorf("%s does not say %q", id, text)
					}
				}
				if f := app.Find("id:" + id).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > 316 {
					t.Errorf("%s at %v leaves the sidebar", id, f)
				}
			}
		})
	}
}

// Every workspace is a card, and that of a conversation takes it out of the groups above until its section folds. Who waits for the user stands in both.
func TestAWorkspaceIsTheCardOfItsConversation(t *testing.T) {
	now := time.Now()
	spaces := []protocol.Workspace{{ID: "w", ProjectID: "shop", Title: "feat/checkout", Branch: "feat/checkout", UpdatedAt: now}, {ID: "asks", ProjectID: "shop", Title: "fix/login", Branch: "fix/login", UpdatedAt: now}, {ID: "empty", ProjectID: "shop", Title: "trunk", Branch: "trunk", UpdatedAt: now}}
	idle := protocol.SessionSnapshot{Provider: "claude", Status: protocol.SessionStatusIdle, UpdatedAt: now}
	works, older, asks, helper := idle, idle, idle, idle
	works.ID, works.WorkspaceID, works.Title, works.Status, works.ActiveTurnID, works.LastUserText = "works", "w", "One step checkout", protocol.SessionStatusRunning, "t", "One step checkout for guests"
	works.LastAssistantText = "The form is done."
	older.ID, older.WorkspaceID, older.Title, older.UpdatedAt = "older", "w", "Compare the forms", now.Add(-time.Hour)
	asks.ID, asks.WorkspaceID, asks.Title, asks.LastAssistantText = "lead", "asks", "Repair the login", "It is being repaired."
	helper.ID, helper.WorkspaceID, helper.Title, helper.ParentSessionID = "helper", "asks", "Run the checks", "lead"
	helper.AttentionRequired, helper.AttentionReason = true, protocol.AttentionPermission
	helper.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "r", SessionID: "helper", ToolName: "Bash", Command: "make check", CreatedAt: now}}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set([]protocol.Project{{ID: "shop", Name: "shop-web"}})
		s.Workspaces.Set(spaces)
		s.Sessions.Set([]protocol.SessionSnapshot{works, older, asks, helper})
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(316, 1200), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	has := func(want bool, queries ...string) {
		t.Helper()
		for _, q := range queries {
			if app.Exists(q) != want {
				t.Errorf("%s is there: %v, want %v", q, !want, want)
			}
		}
	}
	// The words that the title has already give way to the last reply, and a subagent that asks speaks for its workspace.
	has(true, `id:ws-row-w >> text:"One step checkout"`, `id:ws-row-w >> text:"The form is done."`, "id:ws-branch-w", "id:sidebar-quick-older",
		`id:ws-row-asks >> text:"Repair the login"`, `id:ws-row-asks >> text:"make check"`)
	has(false, "id:sidebar-quick-works", "id:sidebar-running", "id:sidebar-quick-lead")
	if card, empty := app.Find("id:ws-row-w").WindowFrame().Size, app.Find("id:ws-row-empty").WindowFrame().Size; empty.Width != card.Width || empty.Height < 46 {
		t.Errorf("a workspace without a conversation is %v, which is no card like %v", empty, card)
	}
	app.Post(func() { s.OpenSession("older") })
	app.Settle()
	app.Press("id:ws-row-w")
	app.Settle()
	if id := s.SelectedSessionID.GetUntracked(); id != "works" {
		t.Errorf("the card opens %q, which it does not show", id)
	}
	app.Press("id:sidebar-section-" + s.Shell.SidebarSections()[0].Key)
	app.HoverOut()
	app.Settle()
	has(false, "id:ws-row-w")
	has(true, "id:sidebar-quick-works", "id:sidebar-quick-lead")
}

// A card keeps its height when its conversation starts, ends or asks, as the ones below it would move under the pointer.
func TestAConversationCardKeepsItsHeight(t *testing.T) {
	// The card of w stands for the newest conversation there, and that of v for the one that changes.
	w := []protocol.Workspace{{ID: "w", ProjectID: "p", Title: "work", Branch: "main", UpdatedAt: time.Now()}, {ID: "v", ProjectID: "p", Title: "other", Branch: "next", UpdatedAt: time.Now()}}
	idle := protocol.SessionSnapshot{ID: "s", WorkspaceID: "w", Provider: "claude", Title: "Release notes", Status: protocol.SessionStatusIdle, UpdatedAt: time.Now(), LastUserText: "Write them", LastAssistantText: "Written."}
	newest := idle
	newest.ID, newest.UpdatedAt = "newest", idle.UpdatedAt.Add(time.Minute)
	both := func(a protocol.SessionSnapshot) []protocol.SessionSnapshot {
		b := a
		b.ID, b.WorkspaceID = "b", "v"
		return []protocol.SessionSnapshot{newest, a, b}
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set([]protocol.Project{{ID: "p", Name: "notes"}})
		s.Workspaces.Set(w)
		s.Sessions.Set(both(idle))
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(316, 800), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	height := func() [2]core.Points {
		return [2]core.Points{app.Find("id:sidebar-quick-s").WindowFrame().Size.Height, app.Find("id:ws-row-v").WindowFrame().Size.Height}
	}
	rests := height()
	for name, change := range map[string]func(*protocol.SessionSnapshot){
		"works": func(a *protocol.SessionSnapshot) { a.Status, a.ActiveTurnID = protocol.SessionStatusRunning, "t" },
		"asks": func(a *protocol.SessionSnapshot) {
			a.AttentionRequired, a.AttentionReason = true, protocol.AttentionPermission
		},
	} {
		app.Post(func() {
			a := idle
			change(&a)
			s.Sessions.Set(both(a))
		})
		app.Settle()
		if got := height(); got != rests {
			t.Errorf("a conversation that %s is %v high, and %v while it rests", name, got, rests)
		}
	}
}

// listOf starts the list of all tasks with a workspace w of project shop that has sessions, and a second one that has none.
func listOf(t *testing.T, sessions ...protocol.SessionSnapshot) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Projects.Set([]protocol.Project{{ID: "shop", Name: "shop-web"}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "shop", Title: "trunk", Branch: "trunk"}, {ID: "empty", ProjectID: "shop", Title: "next", Branch: "next"}})
		s.Sessions.Set(sessions)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(316, 1200), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}))
	app.Settle()
	return app, s
}

// restingSession is a session of workspace w that was active age ago.
func restingSession(id string, age time.Duration) protocol.SessionSnapshot {
	return protocol.SessionSnapshot{ID: id, WorkspaceID: "w", Provider: "claude", Title: "Title of " + id, Status: protocol.SessionStatusIdle, UpdatedAt: time.Now().Add(-age), LastAssistantText: "Said by " + id}
}

// Two conversations of one workspace take turns as its newest. The card keeps the one it shows while the pointer rests on the list, as the other one stands in the list above.
func TestTheCardOfAWorkspaceKeepsItsConversationUnderThePointer(t *testing.T) {
	first, second := restingSession("first", time.Minute), restingSession("second", time.Hour)
	app, s := listOf(t, first, second)
	app.Hover("id:sidebar-quick-second")
	app.Settle()
	app.Post(func() {
		next := second
		next.UpdatedAt = time.Now()
		s.Sessions.Set([]protocol.SessionSnapshot{first, next})
	})
	app.Settle()
	if !app.Exists("id:sidebar-quick-second") || !app.Exists(`id:ws-row-w >> text:"Title of first"`) {
		t.Errorf("under the pointer the list has second: %v, and the card first: %v", app.Exists("id:sidebar-quick-second"), app.Exists(`id:ws-row-w >> text:"Title of first"`))
	}
	app.Press("id:ws-row-w")
	app.Settle()
	if id := s.SelectedSessionID.GetUntracked(); id != "first" {
		t.Errorf("the card of first opens %q", id)
	}
	// It lets go of a conversation that is archived, and the other one leaves the list for it.
	app.Post(func() {
		gone := first
		gone.Archived = true
		s.Sessions.Set([]protocol.SessionSnapshot{gone, second})
	})
	app.Settle()
	if !app.Exists(`id:ws-row-w >> text:"Title of second"`) || app.Exists("id:sidebar-quick-second") {
		t.Errorf("once first is archived the card has second: %v, and the list too: %v", app.Exists(`id:ws-row-w >> text:"Title of second"`), app.Exists("id:sidebar-quick-second"))
	}
	app.HoverOut()
	app.Settle()
	app.Post(func() {
		next := second
		next.UpdatedAt = time.Now()
		s.Sessions.Set([]protocol.SessionSnapshot{first, next})
	})
	app.Settle()
	if !app.Exists("id:sidebar-quick-first") || !app.Exists(`id:ws-row-w >> text:"Title of second"`) {
		t.Error("without the pointer the card does not follow the newest conversation")
	}
}

// The button that lists the conversations of a project is under the pointer when it is pressed, and no conversation may be missing or stand there twice until the pointer leaves.
func TestAProjectThatListsItsConversationsTakesThemAtOnce(t *testing.T) {
	app, _ := listOf(t, restingSession("first", time.Minute), restingSession("second", time.Hour))
	for _, listed := range []bool{true, false} {
		app.Hover("id:project-sessions-shop")
		app.Press("id:project-sessions-shop")
		app.Settle()
		if below, above := app.Exists("id:project-thread-second"), app.Exists("id:sidebar-quick-second"); below != listed || above == listed {
			t.Errorf("with the conversations of the project listed: %v, second stands below it: %v, and at the top: %v", listed, below, above)
		}
	}
}

// Of two conversations that wait, the card has the words of the one that a press opens.
func TestACardAsksForTheConversationThatItOpens(t *testing.T) {
	asks := func(id string, age time.Duration) protocol.SessionSnapshot {
		a := restingSession(id, age)
		a.AttentionRequired, a.AttentionReason = true, protocol.AttentionPermission
		a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "r-" + id, SessionID: id, ToolName: "Bash", Command: "make " + id}}
		return a
	}
	app, s := listOf(t, asks("older", time.Hour), asks("newer", time.Minute), restingSession("newest", time.Second))
	if !app.Exists(`id:ws-row-w >> text:"make newer"`) {
		t.Error("the card does not show what the newer request asks for")
	}
	app.Press("id:ws-row-w")
	app.Settle()
	if id := s.SelectedSessionID.GetUntracked(); id != "newer" {
		t.Errorf("the card opens %q", id)
	}
}

// Once the last conversation of a workspace is archived its card still says what it was about, and not the number that Kaji gave the branch.
func TestACardKeepsTheTitleOfAnArchivedConversation(t *testing.T) {
	gone := restingSession("gone", time.Hour)
	gone.Archived = true
	app, s := listOf(t, gone)
	app.Post(func() {
		name := "kaji/workspace-49844af1"
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "shop", Title: name, Branch: name}})
	})
	app.Settle()
	for _, want := range []string{"Title of gone", "Said by gone"} {
		if !app.Exists(`id:ws-row-w >> text:"` + want + `"`) {
			t.Errorf("the card does not say %q", want)
		}
	}
	app.Press("id:ws-row-w")
	app.Settle()
	if id := s.SelectedSessionID.GetUntracked(); id != "gone" {
		t.Errorf("the card opens %q", id)
	}
}

// Enter and the jump keys open what a press on the card opens, and not the conversation that the daemon happens to list first.
func TestTheKeysOpenTheConversationOnTheCard(t *testing.T) {
	gone := restingSession("gone", time.Minute)
	gone.Archived = true
	for _, c := range []struct {
		name     string
		sessions []protocol.SessionSnapshot
		want     string
	}{
		{"the newest", []protocol.SessionSnapshot{restingSession("older", time.Hour), restingSession("newest", time.Minute)}, "newest"},
		{"an archived one", []protocol.SessionSnapshot{gone}, "gone"},
	} {
		for key, press := range map[string]func(*state.AppState){
			"enter": func(s *state.AppState) { s.Shell.RunSidebarKey("list.open") },
			"jump":  func(s *state.AppState) { s.Shell.JumpToWorkspace(1) },
		} {
			app, s := listOf(t, c.sessions...)
			app.Post(func() {
				s.Workspaces.Set(s.Workspaces.GetUntracked()[:1])
				s.Shell.SidebarCursor.Set("w")
			})
			app.Settle()
			app.Post(func() { press(s) })
			app.Settle()
			if id := s.SelectedSessionID.GetUntracked(); id != c.want {
				t.Errorf("%s: %s opens %q", c.name, key, id)
			}
		}
	}
}

func TestACardLeavesOutOnlyWhatItsTitleSays(t *testing.T) {
	long := strings.Repeat("word ", 60)
	for name, c := range map[string]struct{ title, prompt, answer, want string }{
		"an answer that begins as the title":  {"修复登录", "修复登录", "修复登录完成，三项测试通过。", "修复登录完成，三项测试通过。"},
		"an answer in the same words":         {"Fix", "Fix", "Fixed the retry.", "Fixed the retry."},
		"an answer that is the title":         {"Release notes", "", "Release notes.", ""},
		"the prompt behind a title cut short": {"Make the checkout one st…", "Make the checkout one step for guests", "", ""},
		"a long answer":                       {"Notes", "", long, strings.TrimSpace(long[:cardSaysRunes]) + "…"},
	} {
		s := &protocol.SessionSnapshot{Title: c.title, LastUserText: c.prompt, LastAssistantText: c.answer}
		if got := cardSays(s, state.AttentionIdle, c.title); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestACardNamesItsBranchOnlyWhereTheListDoes(t *testing.T) {
	named := protocol.Workspace{Title: "Guests", Branch: "feat/checkout"}
	same := protocol.Workspace{Title: "feat/checkout", Branch: "feat/checkout"}
	for _, c := range []struct {
		w      protocol.Workspace
		branch bool
		want   string
	}{{named, true, "feat/checkout"}, {named, false, "Guests"}, {same, false, ""}} {
		if got := cardWhere(c.w, "shop", "One step", c.branch); got != c.want {
			t.Errorf("%s with the branch %v: %q, want %q", c.w.Title, c.branch, got, c.want)
		}
	}
}
