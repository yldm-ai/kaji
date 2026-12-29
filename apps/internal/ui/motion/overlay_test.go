package motion

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

// TestPaletteKeepsItsPlaceAsItsMaterialChanges types into a palette on the app's own surface and goes down one row, then turns the screen dark.
func TestPaletteKeepsItsPlaceAsItsMaterialChanges(t *testing.T) {
	t.Run("desktop", func(t *testing.T) { paletteKeepsItsPlace(t, false) })
	t.Run("phone", func(t *testing.T) { paletteKeepsItsPlace(t, true) })
}

func paletteKeepsItsPlace(t *testing.T, overlay bool) {
	var scope *core.Scope
	chosen := ""
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		cx.SetAppearance(core.AppearanceLight)
		ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
		Flat.Provide(cx, func() bool { return true })
		if overlay {
			Overlays.Provide(cx, &Overlay{Sheet: func(cx *core.Scope) core.Style {
				if cx.Dark() {
					return core.Style{Background: core.RGB(0x101010)}
				}
				return core.Style{Background: core.RGB(0xf0f0f0)}
			}})
		}
		return CommandDialog{Open: func() bool { return true }, Command: ui.Command{TestID: "palette", OnSelect: func(id string) { chosen = id }, Items: func() []base.CommandItem {
			return []base.CommandItem{{ID: "fix", Label: "Fix the build"}, {ID: "font", Label: "Font size"}, {ID: "open", Label: "Open"}}
		}}}
	}, nsgotest.Size(1024, 800))
	field := "role:textbox"
	app.WaitFor(field, time.Second)
	app.Type(field, "f")
	app.Key("down")
	app.Settle()

	app.Post(func() { scope.SetAppearance(core.AppearanceDark) })
	app.Settle()
	if got := app.Find(field).Text; got != "f" {
		t.Errorf("%q is left of what was typed", got)
	}
	app.Key("enter")
	app.Settle()
	if chosen != "font" {
		t.Errorf("Return chooses %q and not the row the keyboard was on", chosen)
	}
}
