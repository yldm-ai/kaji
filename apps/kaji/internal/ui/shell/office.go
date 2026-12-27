package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/office"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/officefloor"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
)

var officeScene = office.Scene{
	View: func(cx *core.Scope, floor func() officefloor.Floor, talk func(int), arrive func(room string), controls ...core.Node) core.Node {
		return studio.View(cx, func() studio.Floor { return studio.Floor(floor()) }, talk, arrive, controls...)
	},
	Footprints: studio.OfficeFootprints,
}

func officeScreen(cx *core.Scope, app *state.AppState, leave func()) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		app.ActiveHostID.Get()
		return core.Untracked(cx, func() core.Node { return office.StudioGame(cx, app, officeScene, nil, leave) })
	})
}
