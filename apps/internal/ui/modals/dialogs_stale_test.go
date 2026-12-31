//go:build !js

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startOfflineDialogs(t *testing.T) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, InitialAppearance: "light"})
		return Root{App: st, OpenDesk: func(state.NavSection) {}}.Render(cx)
	}, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	return app, st
}

// TestBotImportPlanGoesWithItsFolder changes the folder and the reply that the plan of an import was made from.
func TestBotImportPlanGoesWithItsFolder(t *testing.T) {
	for _, field := range []string{"bot-import-dir", "bot-import-reply"} {
		t.Run(field, func(t *testing.T) {
			app, st := startOfflineDialogs(t)
			app.Post(func() { st.Bots.NewBotOpen.Set(true); st.Bots.NewBotTab.Set("import") })
			app.WaitFor("id:bot-import-dir", 3*time.Second)
			app.Type("id:bot-import-dir", "/bots/scout")
			app.Post(func() {
				st.Bots.ImportPlan.Set(&protocol.BotImportPlan{SourceDir: "/bots/scout", SuggestedName: "Scout"})
			})
			app.WaitFor("id:bot-import-preview", 3*time.Second)
			app.Type("id:"+field, "/bots/other")
			app.WaitForGone("id:bot-import-preview", 3*time.Second)
		})
	}
}

// TestAddProjectForgetsItsError cancels a clone without a repository and opens the dialog again.
func TestAddProjectForgetsItsError(t *testing.T) {
	app, st := startOfflineDialogs(t)
	open := func() {
		app.Post(func() { st.Shell.AddProjectTab.Set(state.AddProjectClone); st.Shell.AddProjectOpen.Set(true) })
		app.WaitFor("id:add-project-submit", 3*time.Second)
		app.Settle()
	}
	open()
	app.Press("id:add-project-submit")
	message := core.Untracked(st.Scope, func() string { return locales.ShellRepoRequired(st.Scope) })
	app.WaitFor("text:"+message, 3*time.Second)
	app.Press("role:button Cancel")
	app.WaitForGone("id:add-project-submit", 3*time.Second)
	open()
	if app.Exists("text:" + message) {
		t.Error("the dialog opens with the error of the attempt before")
	}
}
