//go:build !js

package shell

import (
	"net"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReportsThatReadTheSame goes through the reports of the same order given twice, whose texts do not differ, and on to the one after them.
func TestReportsThatReadTheSame(t *testing.T) {
	var j *journey
	var cast *core.Memo[[]visitor]
	// Each refused connection makes the app wait for the reports again, so this host takes the connection and never answers.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = silent.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		j = newJourney(cx, state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://" + silent.Addr().String(), SkipFirstRun: true}))
		j.party.game = state.NewStudio(cx, j.app)
		cast = core.NewMemoFunc(cx, j.visitors, visitorsEqual)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{dialogueChoices("choice-", func() visitor { return cast.Get()[0] }, core.Style{})}}
	}, nsgotest.Size(900, 420), nsgotest.Idiom(core.IdiomDesktop))
	// The app says that it is connecting before it dials, from a goroutine that may come late.
	if err := silent.(*net.TCPListener).SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	dialed, err := silent.Accept()
	if err != nil {
		t.Fatal("the app never dialed its host:", err)
	}
	t.Cleanup(func() { _ = dialed.Close() })
	app.Settle()
	next := core.Untracked(j.cx, func() string { return locales.SkyNext(j.cx) })
	var seen []string
	for i := range 4 {
		app.Post(func() {
			if i == 0 {
				report := func(id, title string) protocol.BotItem {
					return protocol.BotItem{ID: id, Title: title, Status: protocol.BotItemClosed, UpdatedAt: time.Unix(1, 0), Studio: &protocol.StudioMission{Lead: "Mira", Phase: "review"}}
				}
				j.app.Bots.StudioItems.Set([]protocol.BotItem{report("first", "Prototype"), report("second", "Prototype"), report("third", "Release")})
				j.here.Set(state.NavFleet)
				j.party.report.Set("first")
			}
			// Without a daemon the app takes the reports for unread again.
			j.party.game.Ready.Set(true)
		})
		app.Settle()
		seen = append(seen, j.party.report.GetUntracked())
		app.Press("label:" + next)
	}
	if want := []string{"first", "second", "third", "first"}; !slices.Equal(seen, want) {
		t.Errorf("Next went through %q, want %q", seen, want)
	}
}
