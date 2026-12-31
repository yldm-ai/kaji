//go:build !js

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRowsSayWhatTheirSessionIsNow gives sessions another title while they are listed, to import one and to share something with one.
func TestRowsSayWhatTheirSessionIsNow(t *testing.T) {
	var st *state.AppState
	query, chosen := (*core.Signal[string])(nil), (*core.Signal[string])(nil)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		query, chosen = core.NewSignal(cx, ""), core.NewSignal(cx, "")
		return core.Group{importSessionDialog(cx, st), shareSessionPicker(cx, st, query, chosen)}
	}, nsgotest.Size(1000, 760), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	list := func(title string, at time.Time) {
		app.Post(func() {
			st.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Shop", Cwd: "/shop"}})
			st.Sessions.Set([]protocol.SessionSnapshot{{ID: "s", WorkspaceID: "w", Provider: "codex", Title: title}})
			st.ProviderSessions.Set([]protocol.ProviderSessionSummary{{Provider: "codex", ProviderSessionID: "p", Title: title, Cwd: "/shop", UpdatedAt: at}})
		})
		app.Settle()
	}
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local)
	list("Read the orders", at)
	app.Post(func() { st.ImportSessionOpen.Set(true) })
	app.WaitFor("id:import-session-codex:p", 3*time.Second)
	list("Compare the orders", at.Add(time.Hour))
	if got := app.Find("id:share-session-s").Props.Label; got != "Compare the orders" {
		t.Errorf("assistive technology calls the session to share with %q", got)
	}
	if !app.Exists("id:import-session-dialog >> text:Compare the orders") || !app.Exists("id:import-session-dialog >> text:2026-12-30 10:00") {
		t.Error("the row of a session to import shows its old title and time")
	}
}
