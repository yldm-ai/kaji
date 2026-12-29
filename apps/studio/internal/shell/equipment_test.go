//go:build !js

package shell

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

// TestAnotherPageOfGearStartsAtItsTop turns the page from far down the first one in a low window.
func TestAnotherPageOfGearStartsAtItsTop(t *testing.T) {
	var j *journey
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		j = newJourney(cx, state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true}))
		j.gear.open.Set(true)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{j.equipmentMenu(cx)}}
	}, nsgotest.Size(500, 420), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	app.ScrollTo("id:gear-items-0", core.Point{Y: 100})
	app.Settle()
	if y := app.Find("id:gear-items-0").Offset.Y; y < 50 {
		t.Fatalf("the first page scrolled only %v", y)
	}
	app.Press("id:gear-page-1")
	app.Settle()
	if y := app.Find("id:gear-items-1").Offset.Y; y > 1 {
		t.Errorf("the second page opens %v down", y)
	}
}
