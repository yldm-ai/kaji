package workspace

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BackgroundOutput shows the end of what a background work item has written, and goes on as it writes more.
func BackgroundOutput(cx *core.Scope, app *state.AppState, sessionID, itemID string) core.Node {
	output, note := core.NewSignal(cx, ""), core.NewSignal(cx, "")
	alive := true
	cx.Cleanup(func() { alive = false })
	var load func()
	load = func() {
		app.LoadBackgroundOutput(sessionID, itemID, func(out protocol.BackgroundWorkOutputResponse, err error) {
			if !alive {
				return
			}
			text := strings.TrimRight(out.Output, "\n")
			switch {
			case err != nil:
				note.Set(app.UserError(err))
			case text == "":
				note.Set(locales.BackgroundWorkNoOutput(cx))
			default:
				if out.Cut {
					text = "…\n" + text
				}
				note.Set("")
			}
			if err == nil {
				output.Set(text)
			}
			cx.AfterFunc(2*time.Second, load)
		})
	}
	load()
	return core.View{TestID: "background-output-" + itemID, Style: core.Style{Gap: 4}, Children: []core.Node{
		core.Show{When: func() bool { return output.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return SelectableToolLog(cx, app, output.Get, func() bool { return true }, nil)
		}},
		core.Show{When: func() bool { return note.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(note.Get, 11.5, ui.Regular, ui.ColorsOf(cx).Muted)
		}},
	}}
}
