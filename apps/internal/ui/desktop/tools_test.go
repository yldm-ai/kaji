//go:build !js

package desktop_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/chat"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/coordinator"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/flow"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/inbox"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// awayApp is a product of several views, on a computer that does not answer.
type awayApp struct {
	*nsgotest.App
	state   *state.AppState
	surface desktop.Surface
}

func startAway(t *testing.T, view string) *awayApp {
	t.Helper()
	a := &awayApp{}
	client := desktop.ADE
	client.Layout = func(cx *core.Scope, app *state.AppState) desktop.Surface {
		board := flow.NewBoard(cx)
		a.surface = desktop.Views(cx, app, "Team", 0, []*desktop.Tool{
			{ID: "inbox", Icon: lucide.Inbox, Title: locales.StudioDeskInbox, Home: state.NavHome, Page: inbox.New(cx).Page},
			{ID: "chat", Icon: lucide.UsersRound, Title: locales.StudioTeam, Home: state.NavBotHub, Page: chat.Page},
			{ID: "coordinator", Icon: lucide.MessagesSquare, Title: locales.PluginsChatTitle, Home: state.NavWorkspace, Page: coordinator.Page, Keeps: coordinator.Keeps},
			{ID: "flow", Icon: lucide.Kanban, Title: locales.FlowBoard, Home: state.NavFleet, Page: board.Page, Keeps: board.Keeps},
		})
		return a.surface
	}
	a.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.state = state.NewAppState(cx, state.BootOptions{Client: client.Client, DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return desktop.Root{Client: client, App: a.state}
	}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{Locale: "en", OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	a.OpenURL = func(string) bool { return false }
	focused.Open(a.App, view)
	return a
}

// highlighted names the tabs of the title bar that are drawn as the one that shows.
func (a *awayApp) highlighted() []string {
	var out []string
	for _, id := range []string{"inbox", "chat", "coordinator", "flow"} {
		if a.Find("id:tool-open-"+id).Style.Background != 0 {
			out = append(out, id)
		}
	}
	return out
}

// The board and the main chat keep the settings to themselves. Every other page that the command center leads to shows, with a way back.
func TestViewsLeadToEveryPage(t *testing.T) {
	for id, page := range map[string]string{"flow": "id:flow", "coordinator": "id:coordinator"} {
		t.Run(id, func(t *testing.T) {
			const wait = 10 * time.Second
			app := startAway(t, id)
			app.WaitFor(page, wait)
			for _, nav := range []state.NavSection{state.NavWorkspace, state.NavSettings} {
				app.Post(func() { app.state.ActiveNav.Set(nav) })
				app.Settle()
				if !app.Exists(page) || app.Exists("id:focus-back") {
					t.Errorf("%s took the place of the view", nav)
				}
				if got := app.highlighted(); !slices.Equal(got, []string{id}) {
					t.Errorf("with %s in the view the tabs %v are highlighted", nav, got)
				}
			}
			for _, nav := range []state.NavSection{state.NavAutomations, state.NavPulls} {
				app.Post(func() { app.state.ActiveNav.Set(nav) })
				app.WaitForGone(page, wait)
				if got := app.highlighted(); len(got) != 0 {
					t.Errorf("the tabs %v are highlighted while %s shows", got, nav)
				}
				app.Press("id:focus-back")
				app.WaitFor(page, wait)
				if got := app.highlighted(); !slices.Equal(got, []string{id}) {
					t.Errorf("back from %s the tabs %v are highlighted", nav, got)
				}
			}
		})
	}
}

// The key that goes back reveals the page it leads to. For the page of the view that is the view, not the console's page of the same place.
func TestGoingBackLeadsToTheView(t *testing.T) {
	for id, home := range map[string]state.NavSection{"chat": state.NavBotHub, "flow": state.NavFleet} {
		t.Run(id, func(t *testing.T) {
			const wait = 10 * time.Second
			app := startAway(t, id)
			for _, nav := range []state.NavSection{state.NavProjects, home} {
				app.Post(func() {
					app.state.ActiveNav.Set(nav)
					app.surface.Reveal()
				})
				app.Settle()
				if away := app.Exists("id:focus-destination"); away != (nav != home) {
					t.Errorf("%s shows the console's page: %t", nav, away)
				}
			}
		})
	}
}

// Only Kaji Studio has the office. Another product opens that app, or offers it, and stays where it is.
func TestOfficeOpensStudio(t *testing.T) {
	app := startAway(t, "chat")
	app.Post(app.state.OpenStudio)
	app.WaitFor("id:studio-app-dialog", 10*time.Second)
	if !app.Exists("id:tool-page-chat") || app.Exists("id:focus-destination") {
		t.Error("the view made way for an office that this app does not have")
	}
}

// A view that waits for its computer looks like one without work, so the window says that the computer does not answer.
func TestViewSaysThatItsComputerIsAway(t *testing.T) {
	app := startAway(t, "inbox")
	app.WaitFor("id:tool-host-problem", 20*time.Second)
	if !app.Exists("id:tool-host-retry") || !app.Exists("id:inbox-refresh") {
		t.Error("the notice has no remedy, or it took the place of the view")
	}
}

// A file, a page, a change or a terminal that the user opens from the conversation in a view shows in the workspace, which has the way back to the view.
func TestToolsOpenFromAView(t *testing.T) {
	const wait = 10 * time.Second
	for id, page := range map[string]string{"flow": "id:flow", "coordinator": "id:coordinator"} {
		t.Run(id, func(t *testing.T) {
			app := startAway(t, id)
			app.WaitFor(page, wait)
			app.Post(func() {
				app.state.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Release", Cwd: "/release"}})
				app.state.SelectedWorkspaceID.Set("w")
				app.state.OpenFiles.Set([]state.OpenFileTab{{Path: "README.md", Content: "# Release"}})
			})
			for name, open := range map[string]func(){
				"file":     func() { app.state.OpenFile("README.md") },
				"change":   func() { app.state.DiffReview.OpenTurn("") },
				"page":     func() { app.state.OpenURLInBrowser("http://127.0.0.1:1/") },
				"terminal": func() { app.state.OpenTerminal("w", "t") },
			} {
				// The second time, the tool is open already and only the view covers it.
				for range 2 {
					app.Post(open)
					app.Settle()
					if !app.Exists("id:focus-destination") || app.Exists(page) {
						t.Fatalf("the view covers the %s", name)
					}
					app.Press("id:focus-back")
					app.WaitFor(page, wait)
				}
			}
		})
	}
}
