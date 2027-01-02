package shellkit

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// themeCard is a card of the picker: the appearance it shows and the scheme it shows it in.
type themeCard struct {
	id, appearance, light, dark string
	label                       func() string
	selected                    func() bool
	pick                        func()
}

// variantLabel names a dark theme variant.
func variantLabel(cx *core.Scope, name string) string {
	switch name {
	case "zinc":
		return locales.ShellThemeZinc(cx)
	case "midnight":
		return locales.ShellThemeMidnight(cx)
	case "claude":
		return locales.ShellThemeClaude(cx)
	case "ghostty":
		return locales.ShellThemeGhostty(cx)
	case "pureBlack":
		return locales.ShellThemePureBlack(cx)
	}
	return name
}

// ThemeModes are the cards for light, dark and the system's choice, each in the colors chosen for it.
func ThemeModes(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{TestID: "theme-picker", Children: []core.Node{themeModes(cx, app, true)}}
}

// themeModes shares one row among its cards when row is set, for a dialog that is narrower than three swatches.
func themeModes(cx *core.Scope, app *state.AppState, row bool) core.Node {
	card := func(appearance string, label func(*core.Scope) string) func() themeCard {
		return func() themeCard {
			return themeCard{
				id: "theme-choice-" + appearance, appearance: appearance, light: app.Shell.LightVariant.Get(), dark: app.Shell.ThemeVariant.Get(),
				label:    func() string { return label(cx) },
				selected: func() bool { return app.AppearancePref.Get() == appearance },
				pick:     func() { _ = app.AppearancePref.Set(appearance) },
			}
		}
	}
	return themeCards(cx, app, "theme-modes", row, []func() themeCard{
		card("light", locales.SettingsThemeLight), card("dark", locales.SettingsThemeDark), card("system", locales.SettingsThemeSystem),
	})
}

// ThemePicker is ThemeModes with the color schemes to choose from, one for light and one for dark.
func ThemePicker(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	schemes := func(appearance string, title func(*core.Scope) string, chosen *core.Persisted[string], choices []theme.SchemeChoice) core.Node {
		cards := make([]func() themeCard, len(choices))
		for i, c := range choices {
			id := c.Name
			if id == "" {
				id = "default"
			}
			card := themeCard{id: "theme-choice-" + appearance + "-" + id, appearance: appearance, light: c.Name, dark: c.Name,
				label: func() string {
					switch {
					case c.Name == "":
						return locales.TerminalThemeKaji(cx)
					case c.Label == "":
						return variantLabel(cx, c.Name)
					}
					return c.Label
				},
				selected: func() bool { return chosen.Get() == c.Name },
				pick: func() {
					_ = chosen.Set(c.Name)
					// Who follows the system keeps doing so and sees the scheme when its turn comes.
					if app.AppearancePref.GetUntracked() != "system" {
						_ = app.AppearancePref.Set(appearance)
					}
				}}
			cards[i] = func() themeCard { return card }
		}
		return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
			theme.Textf(func() string { return title(cx) }, 12, ui.Medium, colors.Muted),
			themeCards(cx, app, "theme-schemes-"+appearance, false, cards),
		}}
	}
	light := append([]theme.SchemeChoice{{}}, theme.SchemeChoices(false)...)
	dark := []theme.SchemeChoice{{}}
	for _, v := range theme.DarkVariants {
		dark = append(dark, theme.SchemeChoice{Name: v.Name})
	}
	return core.View{TestID: "theme-picker", Style: core.Style{Gap: 16}, Children: []core.Node{
		themeModes(cx, app, false),
		schemes("light", locales.TerminalLightTheme, app.Shell.LightVariant, light),
		schemes("dark", locales.TerminalDarkTheme, app.Shell.ThemeVariant, append(dark, theme.SchemeChoices(true)...)),
	}}
}

// themeCards lays cards out as a grid. A page with a look of its own, the phone's, has them in two equal columns.
func themeCards(cx *core.Scope, app *state.AppState, testID string, row bool, cards []func() themeCard) core.Node {
	colors, look := ui.ColorsOf(cx), motion.Look.Use(cx)
	compact := look != nil && look.Theme != nil
	page, size := theme.CampusTheme, core.Style{Width: core.Pt(132)}
	if core.Untracked(cx, app.Workbench) {
		page = theme.DesktopTheme
	}
	if compact {
		page, size = look.Theme, core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	}
	if row && !compact {
		size = core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MaxWidth: core.Pt(132)}
	}
	nodes := make([]core.Node, 0, len(cards)+1)
	for _, card := range cards {
		fixed := core.Untracked(cx, card)
		nodes = append(nodes, motion.Button{
			TestID:    fixed.id,
			LabelFunc: fixed.label,
			OnPress:   func(core.PressEvent) { fixed.pick() },
			Style:     core.Style{Gap: 6, Padding: core.All(6), CornerRadius: 9, BorderWidth: 1.5, AlignItems: core.AlignCenter}.Merge(size),
			StyleFunc: func() core.Style {
				switch {
				case compact && fixed.selected():
					return core.Style{BorderColor: colors.Accent()}
				case fixed.selected():
					return core.Style{BorderColor: colors.Accent(), Background: colors.Now().Selection}
				}
				return core.Style{BorderColor: colors.Line()}
			},
			Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pt(34), CornerRadius: 6, BorderWidth: 1, Direction: core.Row, Overflow: core.Hidden}, StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} }, Children: themePicture(page, card)},
				core.Text{ContentFunc: fixed.label, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Text)},
			},
		})
	}
	if compact {
		// An odd card at the end stays as wide as the others, whose padding and border count on top of their share.
		if len(nodes)%2 == 1 {
			nodes = append(nodes, core.View{Style: core.Style{Padding: core.All(7.5)}.Merge(size)})
		}
		var rows []core.Node
		for pair := range slices.Chunk(nodes, 2) {
			rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: pair})
		}
		return core.View{TestID: testID, Style: core.Style{Gap: 8}, Children: rows}
	}
	return core.View{TestID: testID, Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: nodes}
}

// themePicture shows a card's scheme as it looks, a page with a card and the accent on it; the system's choice is half light and half dark.
func themePicture(page func(string) *core.Theme, card func() themeCard) []core.Node {
	half := func(dark bool) core.Node {
		of := func() core.Palette {
			c := card()
			t := theme.WithLight(page(c.dark), c.light)
			if dark {
				return t.Dark
			}
			return t.Light
		}
		return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6}, StyleFunc: func() core.Style { return core.Style{Background: of().Background} }, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(26), Height: core.Pt(12), CornerRadius: 4}, StyleFunc: func() core.Style { return core.Style{Background: of().SurfacePressed} }},
			core.View{Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), CornerRadius: 6}, StyleFunc: func() core.Style { return core.Style{Background: of().Accent} }},
		}}
	}
	switch card().appearance {
	case "light":
		return []core.Node{half(false)}
	case "system":
		return []core.Node{half(false), half(true)}
	}
	return []core.Node{half(true)}
}
