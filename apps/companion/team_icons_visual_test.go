package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/shell"
)

func TestTeamProjectIconsOnDemo(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{
			SkipFirstRun:      true,
			InitialAppearance: "light",
		})
		return shell.Root{Client: client, App: st}
	},
		nsgotest.Size(390, 844),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}),
	)
	const wait = 15 * time.Second
	app.Settle()
	app.Post(st.StartDemo)
	app.WaitFor("id:tab-team", wait)
	app.Press("id:tab-team")
	app.Press("id:team-show-projects")
	app.WaitFor("id:team-projects", wait)
	app.WaitFor("id:team-project-icon-calendar", wait)
	app.WaitFor("id:team-project-icon-shop", wait)
	if app.Exists("id:team-project-initial-calendar") || app.Exists("id:team-project-initial-shop") {
		t.Fatal("demo projects with icons fell back to initials")
	}
	app.Settle()
	app.Screenshot("phone/team-project-icons")

	app.Post(func() { _ = st.AppearancePref.Set("dark") })
	app.Settle()
	app.Screenshot("phone/team-project-icons-dark")

	app.Post(func() { _ = st.AppearancePref.Set("light") })
	app.Settle()
	app.Press("id:team-project-calendar")
	app.WaitFor("id:team-project-detail-icon-calendar", wait)
	app.Settle()
	app.Screenshot("phone/team-project-detail")
}
