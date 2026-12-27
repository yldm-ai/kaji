//go:build !js && !android

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func TestToastsStandClearOfTheComposer(t *testing.T) {
	const height = 700
	var s *state.AppState
	var beside, under *core.Signal[core.Points]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		beside, under = core.NewSignal(cx, core.Points(256)), core.NewSignal(cx, core.Points(0))
		always := func() bool { return true }
		column := core.NewSignal(cx, core.Points(0))
		return dragdrop.Area{Children: []core.Node{core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1}, Children: []core.Node{
				core.View{
					Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), JustifyContent: core.JustifyEnd},
					OnLayout: func(b core.Bounds) { column.Set(b.Size.Height) },
					Children: []core.Node{ComposerDock(cx, s, nil, always, always, column.Get)},
				},
				core.View{StyleFunc: func() core.Style { return core.Style{Width: core.Pt(beside.Get())} }},
			}},
			core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(under.Get())} }},
			Toasts(s),
		}}}}
	}, nsgotest.Size(1000, height), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Post(func() { s.Toasts.Show(ui.ToastContent{Title: "Message copied", Duration: -1}) })
	app.WaitFor("text:Message copied", 3*time.Second)
	bottom := func() core.Points {
		app.Settle()
		f := app.Find("id:toasts").WindowFrame()
		return f.Origin.Y + f.Size.Height
	}
	composer := func() core.Points { return app.Find("id:session-composer").WindowFrame().Origin.Y }
	if got := bottom(); got > composer() {
		t.Errorf("a toast ends at %v, over the composer at %v", got, composer())
	}

	// A panel under the conversation lifts the composer, and the toast with it.
	before := bottom()
	app.Post(func() { under.Set(200) })
	if got := bottom(); got > composer() || got >= before {
		t.Errorf("over a panel a toast ends at %v, the composer begins at %v, and it ended at %v before", got, composer(), before)
	}
	app.Post(func() { under.Set(0) })

	// Beside a wide tool the composer does not reach under the toasts, which stay in the corner.
	app.Post(func() { beside.Set(480) })
	if got := bottom(); got < height-20 {
		t.Errorf("beside a tool a toast ends at %v, not in the corner of %d", got, height)
	}
}
