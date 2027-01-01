package theme_test

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// readable is the least contrast WCAG AA asks of text this small.
const readable = 4.5

// everyPalette covers the light and dark themes of the desktop and Studio with every scheme. The phone's are checked in its own package palette.
func everyPalette() map[string]core.Palette {
	palettes := map[string]core.Palette{}
	for name, makeTheme := range map[string]func(string) *core.Theme{"desktop": theme.DesktopTheme, "studio": theme.CampusTheme} {
		base := makeTheme("")
		palettes[name+" light"], palettes[name+" dark"] = base.Light, base.Dark
		for _, dark := range theme.DarkNames() {
			palettes[name+" "+dark] = makeTheme(dark).Dark
		}
		for _, light := range theme.SchemeChoices(false) {
			palettes[name+" "+light.Name+" light"] = theme.WithLight(base, light.Name).Light
		}
	}
	return palettes
}

// TestAccentTextIsReadable covers what NSGo's primary button, a badge, a checkbox and the send button draw: the accent's text on each of the accent's fills.
func TestAccentTextIsReadable(t *testing.T) {
	if got := theme.Contrast(core.RGB(0x000000), core.RGB(0xffffff)); math.Abs(got-21) > 0.01 {
		t.Fatalf("black on white is %.2f, want 21", got)
	}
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

// TestStatusTextIsReadable covers the status colors that are text and glyphs on each surface a row or a card lies on, and on the light sidebar's selected row: the dark ones are the dots' own, which reach 3.2 on the default dark selection.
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
		if !dark {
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

// TestQuietTextIsReadableOnTheOpenRow covers the muted text of the sidebar's open row, such as its branch and how long its turn has run, on the highlight as it lies on the desktop's sidebar.
func TestQuietTextIsReadableOnTheOpenRow(t *testing.T) {
	for name, p := range everyPalette() {
		sidebar, _ := p.Color(theme.SidebarRole)
		if got := theme.Contrast(p.TextMuted, theme.Over(p.Selection, sidebar)); got < readable {
			t.Errorf("%s: muted text on the open row is %.2f, want %.1f", name, got, readable)
		}
	}
}

// TestSchemesAreReadable covers what a known scheme's own colors leave too weak for the app's small text: quiet text, links, and what a button of danger says.
func TestSchemesAreReadable(t *testing.T) {
	check := func(name string, p core.Palette) {
		sidebar, _ := p.Color(theme.SidebarRole)
		faint, _ := p.Color("faint")
		for on, surface := range map[string]core.Color{"background": p.Background, "sidebar": sidebar} {
			for what, least := range map[string]struct {
				color core.Color
				ratio float64
			}{"text": {p.Text, 6}, "muted text": {p.TextMuted, readable}, "a link": {p.Accent, readable}, "faint text": {faint, 3.5}} {
				if got := theme.Contrast(least.color, surface); got < least.ratio {
					t.Errorf("%s: %s on the %s is %.2f, want %.1f", name, what, on, got, least.ratio)
				}
			}
		}
		if got := theme.Contrast(p.Danger, p.Background); got < readable {
			t.Errorf("%s: danger is %.2f, want %.1f", name, got, readable)
		}
	}
	for _, s := range theme.SchemeChoices(true) {
		check(s.Label, theme.DesktopTheme(s.Name).Dark)
	}
	for _, s := range theme.SchemeChoices(false) {
		check(s.Label, theme.WithLight(theme.DesktopTheme(""), s.Name).Light)
	}
}

// TestADerivedColorIsNoBrown looks at the colors that things get by themselves: amber, a brown under white letters, is only for who picks it.
func TestADerivedColorIsNoBrown(t *testing.T) {
	seen := map[string]bool{}
	for i := range 500 {
		seen[theme.DeriveIdentityName(strconv.Itoa(i))] = true
	}
	if seen["amber"] || len(seen) != len(theme.IdentityColorNames)-1 {
		t.Errorf("derived colors: %v", seen)
	}
}

// TestALightSchemeLeavesTheDarkOne covers one choice each for light and dark: a light scheme changes nothing of the dark look, an unknown one changes nothing at all, and a window that asks again gets the same theme and draws nothing anew.
func TestALightSchemeLeavesTheDarkOne(t *testing.T) {
	base := theme.DesktopTheme("nord")
	both := theme.WithLight(base, "gruvbox-light")
	if both.Dark.Background != base.Dark.Background || both.Light.Background != core.RGB(0xfbf1c7) || base.Light.Background == both.Light.Background {
		t.Fatalf("Gruvbox Light over Nord has the backgrounds %#x and %#x", both.Light.Background, both.Dark.Background)
	}
	if theme.WithLight(base, "gruvbox-light") != both || theme.WithLight(base, "nord") != base || theme.WithLight(base, "") != base {
		t.Error("the same choice makes another theme")
	}
}
