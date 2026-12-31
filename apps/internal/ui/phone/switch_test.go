//go:build !js

package phone

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/palette"
)

// TestSwitchLooksDisabled dims a switch while it takes no press, as the phone's other controls.
func TestSwitchLooksDisabled(t *testing.T) {
	var off *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(palette.PhoneTheme(""))
		off = core.NewSignal(cx, true)
		return Switch{TestID: "switch", Label: func() string { return "Sounds" }, Checked: func() bool { return false }, Disabled: off.Get, OnChange: func(bool) {}}
	})
	if got := app.Animated("id:switch").Opacity; got < .39 || got > .41 {
		t.Errorf("a disabled switch has the opacity %v", got)
	}
	app.Post(func() { off.Set(false) })
	app.Settle()
	if got := app.Animated("id:switch").Opacity; got != 1 {
		t.Errorf("a switch that can be pressed has the opacity %v", got)
	}
}
