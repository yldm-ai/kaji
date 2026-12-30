package palette

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// readable is the least contrast WCAG AA asks of text this small.
const readable = 4.5

// everyPalette covers the phone's light and dark themes with every scheme.
func everyPalette() map[string]core.Palette {
	base := PhoneTheme("")
	palettes := map[string]core.Palette{"phone light": base.Light, "phone dark": base.Dark}
	for _, dark := range theme.DarkNames() {
		palettes["phone "+dark] = PhoneTheme(dark).Dark
	}
	for _, light := range theme.SchemeChoices(false) {
		palettes["phone "+light.Name+" light"] = theme.WithLight(base, light.Name).Light
	}
	return palettes
}

// TestAccentTextIsReadable covers what NSGo's primary button, a badge, a checkbox and the send button draw: the accent's text on each of the accent's fills.
func TestAccentTextIsReadable(t *testing.T) {
	for name, p := range everyPalette() {
		fill, ok := p.Color("accentFill")
		if !ok {
			t.Fatalf("%s has no accent fill", name)
		}
		for on, c := range map[string]core.Color{"accent": p.Accent, "hovered accent": p.AccentHover, "pressed accent": p.AccentPressed, "accent fill": fill} {
			if got := theme.Contrast(p.AccentText, c); got < readable {
				t.Errorf("%s: text on the %s is %.2f, want %.1f", name, on, got, readable)
			}
		}
	}
}

// TestStatusTextIsReadable covers the status colors that are text and glyphs on each surface a row or a card lies on, and on the selected row of a light scheme. The selection of the phone's own light theme is a tint over other colors.
func TestStatusTextIsReadable(t *testing.T) {
	quiet := core.RGB(0x123456)
	for name, p := range everyPalette() {
		dark := !strings.HasSuffix(name, " light")
		colors := map[string]core.Color{"added lines": theme.TextSuccess(dark), "removed lines": theme.TextDanger(dark)}
		for _, k := range state.AttentionKinds {
			if c := theme.AttentionColor(k, dark, quiet); c != quiet {
				colors[fmt.Sprintf("attention kind %d", k)] = c
			}
		}
		surfaces := map[string]core.Color{"background": p.Background, "surface": p.Surface}
		for _, role := range []string{theme.SidebarRole, "inset"} {
			surfaces[role], _ = p.Color(role)
		}
		if !dark && p.Selection&0xff == 0xff {
			surfaces["selected row"] = p.Selection
		}
		for what, c := range colors {
			for on, surface := range surfaces {
				if got := theme.Contrast(c, surface); got < readable {
					t.Errorf("%s: %s on the %s is %.2f, want %.1f", name, what, on, got, readable)
				}
			}
		}
	}
}
