package phone

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/palette"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestThemeSetsTheBubbleOnThePhone(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	roles := map[string]string{"accentFill": "#7a4fd8", theme.MessageRole: "#204030", theme.MessageTextRole: "#f0fff0"}
	plugins := []protocol.PluginManifest{{ID: "p", Enabled: true, Themes: []protocol.PluginTheme{{ID: "t", Light: roles, Dark: roles}}}}
	cx.SetTheme(theme.PluginTheme("p/t", plugins))
	if c := ColorsOf(cx); c.Mine() != core.RGB(0x204030) || c.OnMine() != core.RGB(0xf0fff0) {
		t.Errorf("the bubble is %#x with %#x", c.Mine(), c.OnMine())
	}
	cx.SetTheme(palette.PhoneTheme(""))
	if c := ColorsOf(cx); c.Mine() != cx.Palette().Colors[palette.PhoneMine] || c.OnMine() != cx.Palette().Colors[palette.PhoneOnMine] {
		t.Error("the phone's own look changed")
	}
}
