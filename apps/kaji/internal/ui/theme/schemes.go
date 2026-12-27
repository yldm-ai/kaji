package theme

import (
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// scheme is a known color scheme for one appearance, with the colors its authors publish. The roles they name no color for, such as a hovered row, lie between the ones they do.
type scheme struct {
	name, label                  string
	ground, side, hover, pressed uint32
	line, border                 uint32
	text, muted, faint           uint32
	accent, danger               uint32
}

// The colors come from the authors' own files, all under the MIT license: Alucard and Dracula from dracula/dracula-theme, Catppuccin from catppuccin/palette, GitHub from primer/primitives, Gruvbox from morhetz/gruvbox, Nord from nordtheme/nord, One from atom/atom, Rosé Pine from rose-pine/palette, Solarized from altercation/solarized and Tokyo Night from tokyo-night/tokyo-night-vscode-theme.
var (
	darkSchemes = []scheme{
		{"catppuccin-mocha", "Catppuccin Mocha", 0x1e1e2e, 0x181825, 0x313244, 0x45475a, 0x313244, 0x45475a, 0xcdd6f4, 0xa6adc8, 0x7f849c, 0xcba6f7, 0xf38ba8},
		{"dracula", "Dracula", 0x282a36, 0x21222c, 0x343746, 0x44475a, 0x383a4a, 0x44475a, 0xf8f8f2, 0xbfc2d6, 0x6272a4, 0xbd93f9, 0xff5555},
		{"github-dark", "GitHub Dark", 0x0d1117, 0x010409, 0x151b23, 0x262c36, 0x262c33, 0x3d444d, 0xf0f6fc, 0x9198a1, 0x7d8590, 0x4493f8, 0xf85149},
		{"gruvbox-dark", "Gruvbox Dark", 0x282828, 0x1d2021, 0x3c3836, 0x504945, 0x3c3836, 0x504945, 0xebdbb2, 0xbdae93, 0x928374, 0xfabd2f, 0xfb4934},
		{"nord", "Nord", 0x2e3440, 0x272c36, 0x3b4252, 0x434c5e, 0x3b4252, 0x4c566a, 0xeceff4, 0xd8dee9, 0x7b88a1, 0x88c0d0, 0xbf616a},
		{"one-dark", "One Dark", 0x282c34, 0x21252b, 0x2c313a, 0x3e4451, 0x353b45, 0x3e4451, 0xd7dae0, 0xabb2bf, 0x828997, 0x61afef, 0xe06c75},
		{"rose-pine", "Rosé Pine", 0x191724, 0x1f1d2e, 0x26233a, 0x403d52, 0x26233a, 0x403d52, 0xe0def4, 0x908caa, 0x6e6a86, 0xc4a7e7, 0xeb6f92},
		{"solarized-dark", "Solarized Dark", 0x002b36, 0x00212b, 0x073642, 0x0f4655, 0x073642, 0x2a5560, 0xeee8d5, 0x93a1a1, 0x839496, 0x268bd2, 0xdc322f},
		{"tokyo-night", "Tokyo Night", 0x1a1b26, 0x16161e, 0x202330, 0x292e42, 0x22253a, 0x363b54, 0xc0caf5, 0xa9b1d6, 0x787c99, 0x7aa2f7, 0xf7768e},
	}
	lightSchemes = []scheme{
		{"alucard", "Alucard", 0xfffbeb, 0xf5f1de, 0xefebd8, 0xe2dfcf, 0xebe7d4, 0xd6d3c2, 0x1f1f1f, 0x6c664b, 0x847e63, 0x644ac9, 0xcb3a2a},
		{"catppuccin-latte", "Catppuccin Latte", 0xeff1f5, 0xe6e9ef, 0xdce0e8, 0xccd0da, 0xccd0da, 0xbcc0cc, 0x4c4f69, 0x5c5f77, 0x7c7f93, 0x8839ef, 0xd20f39},
		{"github-light", "GitHub Light", 0xffffff, 0xf6f8fa, 0xeff2f5, 0xe6eaef, 0xd1d9e0, 0xd1d9e0, 0x1f2328, 0x59636e, 0x818b98, 0x0969da, 0xd1242f},
		{"gruvbox-light", "Gruvbox Light", 0xfbf1c7, 0xf2e5bc, 0xebdbb2, 0xd5c4a1, 0xebdbb2, 0xd5c4a1, 0x3c3836, 0x665c54, 0x7c6f64, 0x076678, 0x9d0006},
		{"one-light", "One Light", 0xfafafa, 0xeaeaeb, 0xe8e8ea, 0xdbdbdc, 0xe5e5e6, 0xd4d4d5, 0x383a42, 0x696c77, 0xa0a1a7, 0x4078f2, 0xe45649},
		{"rose-pine-dawn", "Rosé Pine Dawn", 0xfaf4ed, 0xfffaf3, 0xf2e9e1, 0xdfdad9, 0xf2e9e1, 0xdfdad9, 0x464261, 0x797593, 0x9893a5, 0x907aa9, 0xb4637a},
		{"solarized-light", "Solarized Light", 0xfdf6e3, 0xeee8d5, 0xeee8d5, 0xe3dcc6, 0xe6dfcb, 0xd3cbb7, 0x073642, 0x586e75, 0x657b83, 0x268bd2, 0xdc322f},
		{"tokyo-night-light", "Tokyo Night Light", 0xe6e7ed, 0xd6d8df, 0xdcdee3, 0xc9cbd3, 0xcfd1d8, 0xc1c2c7, 0x343b58, 0x363c4d, 0x707280, 0x2959aa, 0x8c4351},
	}
)

// SchemeChoice is a color scheme the user can pick for one appearance.
type SchemeChoice struct{ Name, Label string }

// SchemeChoices lists the known schemes for the dark or the light appearance, by name. The dark tints of DarkVariants come before them.
func SchemeChoices(dark bool) []SchemeChoice {
	schemes := lightSchemes
	if dark {
		schemes = darkSchemes
	}
	out := make([]SchemeChoice, len(schemes))
	for i, s := range schemes {
		out[i] = SchemeChoice{s.name, s.label}
	}
	return out
}

// DarkNames are the names of all that VariantTheme knows.
func DarkNames() []string {
	names := make([]string, 0, len(DarkVariants)+len(darkSchemes))
	for _, v := range DarkVariants {
		names = append(names, v.Name)
	}
	for _, s := range darkSchemes {
		names = append(names, s.name)
	}
	return names
}

// palette is the scheme over base. Editors draw code larger and on one surface: where a scheme's quiet text, accent or red is too weak for the app's small text, it moves toward the scheme's own text color until it is readable.
func (s *scheme) palette(base core.Palette, dark bool) core.Palette {
	t := &core.Theme{Light: base}
	p := &t.Clone().Light
	ground, side, text := core.RGB(s.ground), core.RGB(s.side), core.RGB(s.text)
	onAccent, field, knob, tint := core.RGB(0xffffff), ground, core.RGB(0xffffff), 0.12
	if dark {
		onAccent, field, knob, tint = ground, side, text, 0.2
	}
	accent := legible(core.RGB(s.accent), text, readable, onAccent, ground, side)
	danger := legible(core.RGB(s.danger), text, readable, ground)
	selection := mix(ground, accent, tint)
	p.Background, p.Surface = ground, ground
	p.SurfaceHover, p.SurfacePressed = core.RGB(s.hover), core.RGB(s.pressed)
	p.Border, p.Text = core.RGB(s.border), text
	p.TextMuted = legible(core.RGB(s.muted), text, readable, ground, side, selection)
	p.Accent, p.AccentText = accent, onAccent
	p.AccentHover, p.AccentPressed = mix(accent, text, 0.12), mix(accent, text, 0.24)
	p.Danger = danger
	p.Selection, p.Focus, p.Scrollbar = selection, accent.Faded(0.8), core.RGB(s.border)
	p.SetColor("inset", side)
	p.SetColor("raised", core.RGB(s.hover))
	p.SetColor("field", field)
	p.SetColor("fieldBorder", core.RGB(s.border))
	p.SetColor("line", core.RGB(s.line))
	p.SetColor("faint", legible(core.RGB(s.faint), text, quiet, ground, side))
	p.SetColor("accentFill", accent)
	p.SetColor("light", text)
	p.SetColor("onLight", ground)
	p.SetColor("track", core.RGB(s.pressed))
	p.SetColor("knob", knob)
	p.SetColor("down", danger)
	p.SetColor(SidebarRole, side)
	return *p
}

type lightOver struct {
	theme *core.Theme
	name  string
}

var (
	withLightMu    sync.Mutex
	withLightCache = map[lightOver]*core.Theme{}
)

// WithLight is t with the light scheme name in place of its light palette, and t itself for a name it does not know. t is one of the themes that live as long as the app.
func WithLight(t *core.Theme, name string) *core.Theme {
	for i := range lightSchemes {
		if lightSchemes[i].name != name {
			continue
		}
		withLightMu.Lock()
		defer withLightMu.Unlock()
		key := lightOver{t, name}
		if withLightCache[key] == nil {
			custom := t.Clone()
			custom.Light = lightSchemes[i].palette(baseDefaultTheme().Light, false)
			withLightCache[key] = custom
		}
		return withLightCache[key]
	}
	return t
}
