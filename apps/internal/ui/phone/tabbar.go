package phone

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/palette"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// tabBarHeight is the bar's and the compose key's, and tabBarClear what a list keeps free over it.
const (
	tabBarHeight core.Points = 60
	tabBarClear  core.Points = 18
)

// Tab is one of the root pages.
type Tab struct {
	TestID   string
	Icon     Icon
	Text     func() string
	Selected func() bool
	// Waits is how much waits for the user there, a dot while another tab shows.
	Waits   func() int
	OnPress func()
}

// tabBarBottom is the bar's distance from the screen's edge: over iOS's home indicator, whose area it reaches into, and clear of Android's navigation bar.
func tabBarBottom(cx *core.Scope) core.Points {
	env := cx.Env()
	safe := env.SafeArea().Bottom
	if env.OS() == core.OSIOS && safe > 0 {
		return safe - 8
	}
	return safe + 14
}

// The system's tab bar on an iPhone, its distance to the screen's edge included, the inset of its capsule within it and the capsule's distance to its top.
const (
	systemBarHeight core.Points = 83
	systemBarInset  core.Points = 21
	systemBarTop    core.Points = 1
)

// TabClearance is what a tab's list leaves free at its end, so its last row stands over the floating bar. TabPage gives it to the page as its bottom inset (core.Insets).
func TabClearance(cx *core.Scope) core.Points {
	if SystemBars(cx) {
		return systemBarHeight + tabBarClear
	}
	return tabBarBottom(cx) + tabBarHeight + tabBarClear
}

// TabBar floats over the root pages: one capsule of tabs, and beside it the round key that starts a new conversation. From iOS 26 the capsule is the system's own tab bar.
func TabBar(cx *core.Scope, compose IconButton, tabs ...Tab) core.Node {
	if SystemBars(cx) {
		return systemTabBar(cx, compose, tabs)
	}
	colors := ColorsOf(cx)
	shadow := []core.BoxShadow{{Color: core.RGB(0).Faded(.18), Offset: core.Point{Y: 6}, Blur: 20}}
	var items []core.Node
	for _, t := range tabs {
		tint := func() core.Color {
			if t.Selected() {
				return colors.Text()
			}
			return colors.Muted()
		}
		waits := func() int {
			if t.Waits == nil {
				return 0
			}
			return t.Waits()
		}
		name := Label(t.Text, TypeTab.Merge(core.Style{MaxWidth: core.Pct(100)}), nil, 1)
		name.MaxFontSizeMultiplier = 1.3
		// A longer name or larger text gets smaller before it is cut.
		name.AdjustsFontSizeToFit, name.MinimumFontScale = true, .55
		name.StyleFunc = func() core.Style {
			s := core.Style{Color: tint()}
			if t.Selected() {
				s.FontWeight = ui.Semibold
			}
			return s
		}
		items = append(items, base.Button{Role: core.RoleTab, TestID: t.TestID, Selected: t.Selected, LabelFunc: func() string {
			if n := waits(); n > 0 {
				return t.Text() + ", " + locales.InboxNeedsYou(cx) + " " + strconv.Itoa(n)
			}
			return t.Text()
		}, OnPress: func(core.PressEvent) { cx.PlayHaptic(core.HapticSelection); t.OnPress() },
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(Target), Gap: 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}.Merge(Rounded(26)),
			StyleFunc: func() core.Style {
				s := core.Style{FocusVisible: focusRingNeg2, Active: activeOpacity70}
				if cx.Env().Window().Width < narrowPhone {
					// Even tabs are about 52 points wide there, too few for アクティビティ, so each takes what its name needs.
					s.FlexShrink, s.Padding = core.Shrink(1), core.Symmetric(0, 1)
				} else {
					s.FlexBasis, s.Padding = core.Pt(0), core.Symmetric(0, 2)
				}
				if t.Selected() {
					s.Background = colors.TabFill()
				}
				return s
			},
			Children: []core.Node{theme.IconOf(t.Icon, 22, tint), name, core.Show{When: func() bool { return !t.Selected() && waits() > 0 }, Then: func(*core.Scope) core.Node {
				return core.View{TestID: t.TestID + "-waits", Style: core.Style{Position: core.Absolute, Top: core.Pt(6), Left: core.Pct(50), Margin: core.Edges{Left: 8}, Width: core.Pt(9), Height: core.Pt(9), CornerRadius: 4.5}, StyleFunc: theme.Filled(colors.WaitingFill)}
			}}},
		})
	}
	return core.View{TestID: "tab-bar", Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), AlignItems: core.AlignCenter}, PointerEvents: core.PointerEventsBoxNone, StyleFunc: func() core.Style {
		return core.Style{Bottom: core.Pt(tabBarBottom(cx))}
	}, Children: []core.Node{core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Direction: core.Row, Gap: 10, Height: core.Pt(tabBarHeight), Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth), Padding: core.Symmetric(0, Inset)}, Children: []core.Node{
		core.View{Role: core.RoleTabList, Label: core.App().Name, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Direction: core.Row, Padding: core.All(3), Shadows: shadow}.Merge(Rounded(30)), StyleFunc: func() core.Style {
			return GlassStyle(cx, colors)
		}, Children: items},
		composeKey(cx, compose, core.Style{Shadows: shadow}),
	}}}}
}

// composeKey is the round key beside the tabs. It is opaque: glass in the light look washes the accent out until the mark on it cannot be read.
func composeKey(cx *core.Scope, compose IconButton, place core.Style) core.Node {
	colors := ColorsOf(cx)
	off := func() bool { return compose.Disabled != nil && compose.Disabled() }
	return base.Button{TestID: compose.TestID, LabelFunc: compose.Label, Disabled: compose.Disabled, OnPress: func(core.PressEvent) { compose.OnPress() },
		Style: core.Style{Width: core.Pt(tabBarHeight), Height: core.Pt(tabBarHeight), CornerRadius: tabBarHeight / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}.Merge(place),
		StyleFunc: func() core.Style {
			if off() {
				return core.Style{Background: colors.Raised(), FocusVisible: focusRing2}
			}
			return core.Style{Background: colors.AccentFill(), FocusVisible: focusRing2, Active: &core.Style{Background: colors.Now().AccentPressed}}
		},
		Children: []core.Node{theme.Icon(lucide.SquarePen, 23, func() core.Color {
			if off() {
				return colors.Faint()
			}
			return colors.OnAccent()
		})}}
}

// systemTabBar is the system's tab bar with the compose key beside it, as the system puts its own search beside the tabs. The system draws the selection, moves it and hides nothing behind it.
func systemTabBar(cx *core.Scope, compose IconButton, tabs []Tab) core.Node {
	bar := func(cx *core.Scope) core.Node {
		return mobile.TabBar{TestID: "tab-bar-system", Label: core.App().Name, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Height: core.Pt(systemBarHeight)},
			ItemsFunc: func() []mobile.TabBarItem {
				items := make([]mobile.TabBarItem, len(tabs))
				for i, t := range tabs {
					items[i] = mobile.TabBarItem{Title: t.Text(), SVG: t.Icon(), TestID: t.TestID}
					if t.Waits != nil && !t.Selected() {
						if n := t.Waits(); n > 0 {
							items[i].Badge = mobile.TabBadge{Text: strconv.Itoa(n)}
						}
					}
				}
				return items
			},
			Selected: func() int { return slices.IndexFunc(tabs, func(t Tab) bool { return t.Selected() }) },
			// The tab that shows can be pressed as well, which goes to its start.
			OnChange: func(i int) { cx.PlayHaptic(core.HapticSelection); tabs[i].OnPress() },
		}
	}
	return core.View{TestID: "tab-bar", PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), AlignItems: core.AlignCenter}, Children: []core.Node{
		core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, MinHeight: core.Pt(systemBarHeight), Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth)}, Children: []core.Node{
			waitingBadges(cx, bar),
			composeKey(cx, compose, core.Style{Margin: core.Edges{Top: systemBarTop, Right: systemBarInset, Left: 10 - systemBarInset}}),
		}},
	}}
}

// waitingBadges builds bar in the theme of barTheme.
func waitingBadges(cx *core.Scope, bar func(*core.Scope) core.Node) core.Node {
	var badges *core.Scope
	// The effect is cx's own: a theme read under badges is the one it gives them.
	cx.Effect(func() {
		t := barTheme(cx.Theme())
		if badges != nil {
			cx.Untrack(func() { badges.SetTheme(t) })
		}
	})
	return core.Func(func(cx *core.Scope) core.Node {
		badges = cx
		cx.SetTheme(core.Untracked(cx, func() *core.Theme { return barTheme(cx.Theme()) }))
		return bar(cx)
	})
}

// barTheme has the colors that the system's bar takes from a theme: the danger for its badges, which is the orange of what waits for the user, and the accent for the selected tab, which is the accent as text.
func barTheme(t *core.Theme) *core.Theme {
	t = t.Clone()
	for _, p := range []*core.Palette{&t.Light, &t.Dark} {
		if c, ok := p.Colors[palette.PhoneWaitingFill]; ok {
			p.Danger = c
		}
		if c, ok := p.Colors[palette.PhoneAccentText]; ok {
			p.Accent = c
		}
	}
	return t
}
