//go:build !js

package sheets

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestNewBotGroupKeepsWhatARefusalLeft fills the form, has the host refuse it, and finds the form as it was.
func TestNewBotGroupKeepsWhatARefusalLeft(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, release, asked := modalstest.StartRefusing(t, idiom, protocol.MsgBotGroupUpsertReq, dialogs(idiom))
			st.Bots.NewBotGroupOpen.Set(true)
			app.WaitFor("id:new-bot-group-name", 3*time.Second)
			app.Type("id:new-bot-group-name", "Reviewers")
			app.Type("id:new-bot-group-desc", "Reads every change")
			pressTwice(app, "id:new-bot-group-submit")
			app.WaitUntil(5*time.Second, func() bool { return asked.Load() > 0 })
			release <- struct{}{}
			app.WaitUntil(5*time.Second, func() bool { return !st.Bots.Busy.GetUntracked() && app.Enabled("id:new-bot-group-submit") })
			app.Settle()
			if name, desc := app.Find("id:new-bot-group-name").Text, app.Find("id:new-bot-group-desc").Text; name != "Reviewers" || desc != "Reads every change" {
				t.Errorf("after the refusal the form reads %q and %q", name, desc)
			}
			if n := asked.Load(); n != 1 {
				t.Errorf("two presses asked for %d groups", n)
			}
		})
	}
}

// TestImportListsLocalTimesAndImportsOnce shows a session saved in another time zone, whose time only the desktop spells out, and presses Import twice.
func TestImportListsLocalTimesAndImportsOnce(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			at := time.Date(2026, time.March, 4, 12, 30, 0, 0, time.Local)
			_, offset := at.Zone()
			app, st, release, asked := modalstest.StartRefusing(t, idiom, protocol.MsgCreateSessionReq, dialogs(idiom), protocol.ProviderSessionSummary{Provider: "codex", ProviderSessionID: "s", Cwd: "/work", Title: "Fix the login", UpdatedAt: at.In(time.FixedZone("elsewhere", offset-5*3600))})
			st.ImportSessionOpen.Set(true)
			app.WaitFor("text:Fix the login", 3*time.Second)
			if idiom == core.IdiomDesktop {
				app.WaitFor("text:2026-03-04 12:30", 3*time.Second)
			}
			const press = "id:import-session-codex:s"
			pressTwice(app, press)
			app.WaitUntil(5*time.Second, func() bool { return asked.Load() > 0 })
			release <- struct{}{}
			app.WaitUntil(5*time.Second, func() bool { return app.Enabled(press) })
			app.Settle()
			if n := asked.Load(); n != 1 {
				t.Errorf("two presses imported the session %d times", n)
			}
		})
	}
}

// pressTwice presses what selector names, and once more if that still takes a press.
func pressTwice(app *nsgotest.App, selector string) {
	app.Press(selector)
	if app.Enabled(selector) {
		app.Press(selector)
	}
}
