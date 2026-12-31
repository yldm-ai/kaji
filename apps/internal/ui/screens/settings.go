// Package screens holds the pages beside a workspace that more than one layout or client uses: settings, bots, fleet and boards, projects, plugins, schedules, workflows, the remote desktop and usage, as whole screens or as the views and data that the phone's pages are built from. Those that only computers show are in apps/internal/ui/desktop/screens.
package screens

import (
	"cmp"
	"context"
	"maps"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/pet"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens/settingsdata"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsSectionView is how Settings shows a section of state.SettingsSections: its row in the section list and its page.
type settingsSectionView struct {
	Icon   func() *core.SVG
	Label  func(cx *core.Scope) string
	render func(cx *core.Scope, app *state.AppState) core.Node
}

// SettingsSectionViews holds the view of every section of state.SettingsSections.
var SettingsSectionViews = map[string]settingsSectionView{
	state.SettingsGeneral:       {lucide.SlidersHorizontal, locales.SettingsGeneral, settingsGeneral},
	state.SettingsAppearance:    {lucide.Palette, locales.SettingsAppearance, settingsAppearance},
	state.SettingsNotifications: {lucide.Bell, locales.SettingsNotifications, settingsNotifications},
	state.SettingsShortcuts:     {lucide.Keyboard, locales.SettingsShortcuts, settingsShortcuts},
	state.SettingsVoice:         {lucide.Mic, locales.SettingsVoice, settingsVoiceAndSpeech},
	state.SettingsProviders:     {lucide.Bot, locales.SettingsProviders, settingsProviders},
	state.SettingsModels:        {lucide.BrainCircuit, locales.SettingsModels, settingsModels},
	state.SettingsProfiles:      {lucide.UserCheck, locales.SettingsProfiles, settingsProfilesAndSkills},
	state.SettingsPrompts:       {lucide.ScrollText, locales.SettingsPrompts, settingsPrompts},
	state.SettingsSessionTools:  {lucide.Wrench, locales.SettingsSessionTools, settingsSessionTools},
	state.SettingsMcp:           {lucide.Cable, locales.McpTitle, settingsMcp},
	state.SettingsHooks:         {lucide.Terminal, locales.HooksTitle, settingsToolHooks},
	state.SettingsBots:          {lucide.Bot, locales.BotsSettingsTitle, settingsBots},
	state.SettingsStudio:        {lucide.Building, locales.SettingsStudio, settingsStudio},
	state.SettingsWorktrees:     {lucide.GitBranch, locales.SettingsWorktrees, settingsWorktrees},
	state.SettingsIntegrations:  {lucide.Layers, locales.SettingsIntegrations, settingsIntegrations},
	state.SettingsSecrets:       {lucide.KeyRound, locales.SecretsTitle, settingsSecrets},
	state.SettingsSharedPages:   {lucide.Share2, locales.SharedPagesTitle, settingsSharedPages},
	state.SettingsHosts:         {lucide.Server, locales.SettingsHosts, settingsHosts},
	state.SettingsDevices:       {lucide.MonitorSmartphone, locales.SettingsDevices, connectedDevicesSection},
	state.SettingsAccess:        {lucide.ShieldCheck, locales.SettingsAccess, settingsAccess},
	state.SettingsTunnels:       {lucide.Globe, locales.SettingsTunnelsHub, settingsTunnelsAndHub},
	state.SettingsDaemon:        {lucide.ServerCog, locales.SettingsDaemon, settingsDaemonSection},
	state.SettingsPlugins:       {lucide.Puzzle, locales.NavPlugins, settingsPlugins},
	state.SettingsAbout:         {lucide.Info, locales.SettingsAbout, settingsAbout},
}

// settingsGroupLabel names a group of the section list.
func settingsGroupLabel(cx *core.Scope, g state.SettingsGroup) string {
	switch g {
	case state.SettingsGroupSessions:
		return locales.SettingsGroupSessions(cx)
	case state.SettingsGroupCode:
		return locales.SettingsGroupCode(cx)
	case state.SettingsGroupConnections:
		return locales.SettingsGroupConnections(cx)
	}
	return locales.SettingsGeneral(cx)
}

// SettingsSectionInfo is how the command center shows a section of state.SettingsSections: its name, its group's name ("" for Plugins and About, which have none) and its icon.
func SettingsSectionInfo(cx *core.Scope, sec state.SettingsSectionDef) (label, group string, icon func() *core.SVG) {
	v := SettingsSectionViews[sec.ID]
	if sec.Group != "" {
		group = settingsGroupLabel(cx, sec.Group)
	}
	return v.Label(cx), group, v.Icon
}

// settingsDisclosure shares the same full-row button and expansion semantics across the navigation and the General form.
func settingsDisclosure(cx *core.Scope, id string, icon func() *core.SVG, label func() string, open func() bool, toggle func(), summary func() string) motion.Button {
	colors := ui.ColorsOf(cx)
	compact := core.Untracked(cx, compactMemo(cx).Get)
	size, mark := core.Points(14), core.Node(motion.Crest(icon, 24, open))
	style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(10, 12), MinHeight: core.Pt(44), CornerRadius: 8}
	if Pages.Use(cx) != nil && motion.Look.Use(cx) != nil {
		// A row of the phone's settings cards.
		size, mark = 16, core.View{Style: core.Style{Width: core.Pt(21)}, Children: []core.Node{theme.Icon(icon, 21, colors.Muted)}}
		style.Gap, style.Padding, style.MinHeight, style.CornerRadius = 13, core.Symmetric(10, Pages.Use(cx).Inset), core.Pt(50), 0
	} else if compact {
		size, mark = 16, core.View{Style: core.Style{Width: core.Pt(22), AlignItems: core.AlignCenter}, Children: []core.Node{theme.Icon(icon, 20, colors.Muted)}}
	}
	title := theme.Textf(label, size, ui.Regular, colors.Text)
	title.Style.FlexShrink = core.Shrink(1)
	title.Style.FlexGrow = 1
	title.Style.MinWidth = core.Pt(0)
	children := []core.Node{mark, title}
	if summary != nil {
		children = append(children, theme.Textf(summary, 12, ui.Regular, colors.Muted))
	}
	children = append(children, settingsArrow(cx, open))
	return motion.Button{
		TestID: id, LabelFunc: label, HintFunc: summary, Expanded: open,
		OnPress:   func(core.PressEvent) { toggle() },
		Style:     style,
		StyleFunc: func() core.Style { return core.Style{FocusVisible: ui.FocusRing(2)} },
		Children:  children,
	}
}

func settingsArrow(cx *core.Scope, open func() bool) core.Node {
	return theme.IconOf(func() *core.SVG {
		if open() {
			return lucide.ChevronDown()
		}
		return lucide.ChevronRight()
	}, 14, ui.ColorsOf(cx).Muted)
}

// settingsGroupIcon is the icon of a group of the section list.
func settingsGroupIcon(g state.SettingsGroup) func() *core.SVG {
	switch g {
	case state.SettingsGroupCode:
		return lucide.Braces
	case state.SettingsGroupConnections:
		return lucide.Network
	}
	return lucide.Bot
}

func settingsGroupButton(cx *core.Scope, g state.SettingsGroup, expanded *core.Signal[state.SettingsGroup]) motion.Button {
	open := func() bool { return expanded.Get() == g }
	btn := settingsStar("settings-group-"+string(g), settingsGroupIcon(g), func() string { return settingsGroupLabel(cx, g) }, open, func() {
		if expanded.GetUntracked() == g {
			expanded.Set("")
		} else {
			expanded.Set(g)
		}
	})
	btn.Expanded = open
	return btn
}

func settingsStar(id string, icon func() *core.SVG, label func() string, lit func() bool, press func()) motion.Button {
	return motion.Button{
		TestID: id, LabelFunc: label, Tooltip: core.Text{ContentFunc: label}, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(76), AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 1), CornerRadius: 16, Hover: &core.Style{Background: core.RGBA(0x52decc, .13)}},
		Children: []core.Node{
			motion.Crest(icon, 46, lit),
			core.Text{ContentFunc: label, MaxLines: 2, Style: core.Style{FontSize: 12, TextAlign: core.TextAlignCenter, Color: core.RGB(0xd7eaf0)}, StyleFunc: func() core.Style {
				if lit() {
					return core.Style{Color: motion.Gilt(), FontWeight: core.FontWeightSemibold}
				}
				return core.Style{}
			}},
		},
	}
}

var relayRingPoints = func() (pts [240][2]float32) {
	for i := range pts {
		a := float64(i) * math.Pi / 120
		s, c := math.Sincos(a)
		pts[i] = [2]float32{.5 + .36*float32(s), .5 - .37*float32(c)}
	}
	return pts
}()

// Keep the buttons in keyboard order as the connected stars orbit the relay.
func relayChart(cx *core.Scope, stars []core.Node) core.Node {
	point := func(a float64) (float32, float32) {
		return .5 + .36*float32(math.Sin(a)), .5 - .37*float32(math.Cos(a))
	}
	nodes := []core.Node{
		core.Canvas{Style: core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100), PointerEvents: core.PointerEventsNone}, Draw: func(d *core.Drawing, s core.Size) {
			w, h := float32(s.Width), float32(s.Height)
			d.SetFillColor(core.RGBA(0xffda90, .65)).BeginPath()
			for i := range relayRingPoints {
				p := relayRingPoints[i]
				d.Rect(p[0]*w, p[1]*h, 2, 2)
			}
			d.Fill()
		}},
		motion.Miniature("relay", 300, 194),
		theme.Textf(func() string { return locales.CampusRelay(cx) }, 21, ui.Semibold, motion.Gilt),
	}
	for i, star := range stars {
		x, y := point(float64(i) * 2 * math.Pi / float64(len(stars)))
		nodes = append(nodes, core.View{Style: core.Style{Position: core.Absolute, Left: core.Pct(x*100 - 9), Top: core.Pct(y * 100), Margin: core.Edges{Top: -34}, Width: core.Pct(18), Height: core.Pt(96), AlignItems: core.AlignCenter}, Children: []core.Node{star}})
	}
	return core.View{TestID: "relay-chart", Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(990), MaxHeight: core.Pt(670), FlexGrow: 1, AlignSelf: core.AlignCenter, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gradients: []core.Gradient{core.RadialGradient(core.RGBA(0x5eedd6, .22), core.Transparent)}}, Children: nodes}
}

func stationInstrument(id string) string {
	switch id {
	case state.SettingsAppearance:
		return "pane-design"
	case state.SettingsSecrets, state.SettingsAccess:
		return "lockbox"
	case state.SettingsProviders, state.SettingsBots, state.SettingsStudio, state.SettingsProfiles:
		return "guild"
	case state.SettingsModels, state.SettingsSessionTools, state.SettingsMcp, state.SettingsHooks, state.SettingsPlugins:
		return "flask"
	case state.SettingsWorktrees:
		return "pane-git"
	case state.SettingsHosts, state.SettingsDevices, state.SettingsVoice:
		return "relay"
	case state.SettingsDaemon, state.SettingsShortcuts:
		return "pane-terminal"
	case state.SettingsTunnels, state.SettingsIntegrations:
		return "pane-browser"
	case state.SettingsPrompts, state.SettingsNotifications:
		return "pane-chat"
	default:
		return "astrolabe"
	}
}

var relayInventory = core.NewKey[bool]("kaji.relayInventory", false)

// The host uses the constellation. A phone opens one destination at a time.
func SettingsScreen(cx *core.Scope, app *state.AppState, fromMap bool) core.Node {
	// A phone's page of one section is pushed over the list (PhoneSettingsPage).
	layout := Pages.Use(cx)
	pageOpen, pushed := app.Shell.DetailOpen, layout != nil && layout.Pushed(cx)
	wide := core.NewMemo(cx, func() bool {
		win := cx.Env().Window()
		return fromMap && layout == nil && win.Width >= 920 && win.Height >= 700 && !app.SidebarOpen.Get()
	}).Get
	chart := func() bool { return wide() && !pageOpen.Get() }
	colors := ui.ColorsOf(cx)

	// Follow deep links as well as clicks. Opening another group only previews its destinations until a page is selected.
	expanded := core.NewSignal(cx, state.SettingsGroup(""))
	cx.Effect(func() {
		active := app.SettingsSection.Get()
		for _, sec := range state.SettingsSections {
			if sec.ID == active {
				expanded.Set(sec.Group)
				return
			}
		}
	})
	// Primary stars stay put when a group reveals its destinations below.
	var stars, branches []core.Node
	var previous state.SettingsGroup
	for _, sec := range state.SettingsSections {
		g := sec.Group
		v := SettingsSectionViews[sec.ID]
		selected := func() bool { return app.SettingsSection.Get() == sec.ID }
		open := func() {
			app.SettingsSection.Set(sec.ID)
			expanded.Set(g)
			if fromMap {
				pageOpen.Set(true)
			}
		}
		label := func() string { return v.Label(cx) }
		if g == "" || g == state.SettingsGroupGeneral {
			btn := settingsStar("settings-nav-"+sec.ID, v.Icon, label, selected, open)
			btn.Selected = selected
			stars = append(stars, btn)
			continue
		}
		if previous != g {
			stars = append(stars, settingsGroupButton(cx, g, expanded))
			previous = g
		}
		branches = append(branches, core.Show{When: func() bool { return expanded.Get() == g }, Then: func(cx *core.Scope) core.Node {
			return motion.Button{TestID: "settings-nav-" + sec.ID, LabelFunc: label, Selected: selected, OnPress: func(core.PressEvent) { open() },
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(5, 8), CornerRadius: 20, Hover: &core.Style{Background: core.RGBA(0x52decc, .15)}},
				Children: []core.Node{motion.Crest(v.Icon, 30, selected), theme.Textf(label, 13, ui.Medium, colors.Text)}}
		}})
	}
	// The phone's app shows Settings the way the phone's own settings do: the sections as a grouped list, each opening its page in the list's place (state.ShellUIState.DetailOpen), with back to the list.

	listShown := func() bool { return layout != nil && !pushed && !pageOpen.Get() }
	// Pages are built as their section shows, each one's setting rows scrolled to and highlighted from here (settingItem).
	scroll := &settingsScroll{scroll: &core.Ref{}, content: &core.Ref{}}
	settingsScrollKey.Provide(cx, scroll)
	// The pages share the column, so each starts at its top rather than where the one before was. A setting that is opened scrolls itself into view after this.
	cx.Effect(func() {
		app.SettingsSection.Get()
		cx.Untrack(func() { scroll.scroll.ScrollTo(core.Point{}, false) })
	})
	motion.RevealChapter.Provide(cx, app.SettingsHighlight.Get)
	relayInventory.Provide(cx, fromMap)
	// Suppress the duplicate title in the first section.
	settingsHeaderKey.Provide(cx, func() string {
		if layout == nil || pushed || pageOpen.Get() {
			return SettingsSectionViews[app.SettingsSection.Get()].Label(cx)
		}
		return ""
	})
	pages := make([]core.Node, 0, len(state.SettingsSections))
	for _, sec := range state.SettingsSections {
		id, render := sec.ID, SettingsSectionViews[sec.ID].render
		pages = append(pages, core.Show{
			When: func() bool { return app.SettingsSection.Get() == id },
			Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "settings-page-" + id, Style: core.Style{Gap: 16}, Children: []core.Node{
					core.Show{When: func() bool { return layout == nil }, Then: func(cx *core.Scope) core.Node {
						label := func() string { return SettingsSectionViews[id].Label(cx) }
						group := func() string {
							if sec.Group == "" {
								return ""
							}
							return settingsGroupLabel(cx, sec.Group)
						}
						title := colors.Accent
						if app.Workbench() {
							title = colors.Text
						}
						return core.View{TestID: "sigil-" + id, Style: core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignCenter}, Children: []core.Node{
							core.Show{When: func() bool { return !app.Workbench() }, Then: func(*core.Scope) core.Node { return motion.Miniature(stationInstrument(id), 84, 74) }},
							core.View{Style: core.Style{FlexGrow: 1, Gap: 2}, Children: []core.Node{
								core.Show{When: func() bool { return group() != "" && group() != label() }, Then: func(*core.Scope) core.Node { return theme.Textf(group, 11, ui.Medium, colors.Muted) }}, theme.Textf(label, 18, ui.Semibold, title),
							}},
							core.Show{When: wide, Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "relay-return", Icon: lucide.Radio, TextFunc: func() string { return locales.CampusRelay(cx) }, Variant: ui.ButtonOutline, OnPress: func() { pageOpen.Set(false) }}
							}},
						}}
					}},
					render(cx, app),
				}}
			},
		})
	}

	screen := new(core.Ref)
	return core.View{
		TestID: "screen-settings",
		Ref:    screen,
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},

		Children: []core.Node{
			ScreenHeader(cx, app, lucide.Settings, func() string {
				if layout != nil && (pushed || pageOpen.Get()) {
					return SettingsSectionViews[app.SettingsSection.Get()].Label(cx)
				}
				return locales.NavSettings(cx)
			}, core.Show{
				// With several hosts the pages that set up a daemon say whose, and can go to another's.
				When: func() bool { return layout == nil && app.MultiHost() },
				Then: func(cx *core.Scope) core.Node { return settingsHostSwitcher(cx, app) },
			}),
			motion.Reveal{
				In:   screen,
				When: listShown,
				Then: func(cx *core.Scope) core.Node { return layout.Settings(cx, app) },
			},
			core.Show{
				When: func() bool { return layout == nil && !app.Workbench() },
				Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "settings-constellation", Style: core.Style{FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
						if chart() {
							return core.Style{FlexGrow: 1, JustifyContent: core.JustifyCenter, Background: motion.Deep()}
						}
						return core.Style{}
					}, Children: []core.Node{
						core.Show{When: chart, Then: func(cx *core.Scope) core.Node { return relayChart(cx, stars) }, Else: func(cx *core.Scope) core.Node {
							return core.Scroll{TestID: "settings-section-strip", Horizontal: true, Style: core.Style{Background: motion.Deep(), FlexShrink: core.NoShrink}, Children: []core.Node{
								core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, Padding: core.Symmetric(6, 10)}, Children: []core.Node{
									core.View{Style: core.Style{Position: core.Absolute, Left: core.Pct(5), Right: core.Pct(5), Top: core.Pt(33), Height: core.Pt(1), Background: core.RGBA(0xffda90, .52), PointerEvents: core.PointerEventsNone}},
									core.Group(stars),
								}},
							}}
						}},
						core.Show{When: func() bool { g := expanded.Get(); return g != "" && g != state.SettingsGroupGeneral }, Then: func(cx *core.Scope) core.Node {
							return core.Scroll{Horizontal: true, Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
								core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, JustifyContent: core.JustifyCenter, Gap: 4}, Children: branches},
							}}
						}},
					}}
				},
			},
			core.Show{When: func() bool { return !listShown() && !chart() }, Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0)},
					Children: []core.Node{
						core.Show{When: func() bool { return layout == nil && app.Workbench() }, Then: func(cx *core.Scope) core.Node { return settingsColumn(cx, app) }},
						// Settings detail column (max 720pt)
						core.Scroll{
							Ref:   scroll.scroll,
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								core.View{
									Ref:   scroll.content,
									Style: core.Style{Padding: core.All(16), AlignItems: core.AlignCenter},
									StyleFunc: func() core.Style {
										if layout != nil {
											return core.Style{Padding: core.Edges{Top: 4, Right: 16, Bottom: 24, Left: 16}, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}}
										}
										return core.Style{}
									},
									Children: []core.Node{
										core.View{
											TestID:   "settings-detail-host",
											Style:    core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20, Animated: motion.Swap(cx, func() { app.SettingsSection.Get() })},
											Children: pages,
										},
									},
								},
							},
						},
					},
				}
			}},
		},
	}
}

// settingsHostSwitcher names the host the settings of a daemon belong to, with the menu of hosts.
func settingsHostSwitcher(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return shellkit.HostSwitcher(cx, app, "settings-host", ui.Button{Variant: ui.ButtonOutline, Size: ui.SizeSmall}, motion.MenuFace{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(5, 10), MaxWidth: core.Pt(240)},
		Children: []core.Node{
			shellkit.HostDot(cx, app),
			core.Text{ContentFunc: app.ActiveHostName, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
			theme.Icon(lucide.ChevronsUpDown, 12, colors.Muted),
		},
	})
}

// settingsScroll is the Settings detail column, which a setting row scrolls itself into view in.
type settingsScroll struct{ scroll, content *core.Ref }

// settingsHeaderKey identifies the title already shown by the host or field radio.
var settingsHeaderKey = core.NewKey[func() string]("kaji.settingsHeader", nil)

// Suppress duplicate section headings.
func sectionTitle(cx *core.Scope, title func(*core.Scope) string) func() string {
	header := settingsHeaderKey.Use(cx)
	return func() string {
		t := title(cx)
		if header != nil && header() == t {
			return ""
		}
		return t
	}
}

// settingsScrollKey gives the setting rows of a Settings page the column they show in.
var settingsScrollKey = core.NewKey[*settingsScroll]("kaji.settingsScroll", nil)

// settingItem is the row of the setting id names in state.SettingsIndex: state.AppState.OpenSetting scrolls it into view and highlights it for a moment.
func settingItem(cx *core.Scope, app *state.AppState, id string, row core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	scroll := settingsScrollKey.Use(cx)
	ref := &core.Ref{}
	highlighted := func() bool { return app.SettingsHighlight.Get() == id }
	if r, ok := row.(motion.FormRow); ok && r.TestID == "" && motion.Look.Use(cx) != nil {
		// The page of a choice is found by its row's name.
		r.TestID = "settings-row-" + id
		row = r
	}
	cx.Effect(func() {
		if !highlighted() || scroll == nil {
			return
		}
		cx.Untrack(func() {
			ref.Measure(func(_, page core.Bounds, ok bool) {
				if !ok || app.SettingsHighlight.GetUntracked() != id {
					return
				}
				app.SettingVisible(id)
				if content, ok := scroll.content.Bounds(); ok {
					scroll.scroll.ScrollTo(core.Point{Y: max(page.Origin.Y-content.Origin.Y-48, 0)}, true)
				}
			})
		})
	})
	item := core.View{TestID: "settings-item-" + id, Ref: ref, Children: []core.Node{row}}
	if motion.Look.Use(cx) != nil {
		item.StyleFunc = func() core.Style {
			if highlighted() {
				return core.Style{Background: ui.Alpha(colors.Accent(), 0.16)}
			}
			return core.Style{}
		}
		return item
	}
	// A wide window's rows have a background of their own, so the highlight lies over them.
	item.Children = append(item.Children, core.Show{When: highlighted, Then: func(*core.Scope) core.Node {
		return core.View{
			TestID:        "settings-highlight",
			PointerEvents: core.PointerEventsNone,
			Style:         core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), CornerRadius: 10, BorderWidth: 2},
			StyleFunc: func() core.Style {
				return core.Style{Background: ui.Alpha(colors.Accent(), 0.16), BorderColor: colors.Accent()}
			},
		}
	}})
	return item
}

// Keep a linked row visible after the temporary search highlight fades.
func settingsOptions(cx *core.Scope, app *state.AppState, id string, icon func() *core.SVG, title func(*core.Scope) string, items []string, flags func(protocol.DaemonConfig) []bool, rows func(*core.Scope) core.Node) core.Node {
	open := core.NewSignal(cx, false)
	cx.Effect(func() {
		if slices.Contains(items, app.SettingsHighlight.Get()) {
			open.Set(true)
		}
	})
	summary := func() string {
		if !app.ConfigKnown() {
			return "—"
		}
		count := 0
		for _, enabled := range flags(app.DaemonConfig.Get()) {
			if enabled {
				count++
			}
		}
		if count == 0 {
			return locales.SettingsAllOff(cx)
		}
		return locales.SettingsEnabledCount(cx, strconv.Itoa(count))
	}
	return core.Group{
		settingsDisclosure(cx, id, icon, func() string { return title(cx) }, open.Get, func() { open.Set(!open.GetUntracked()) }, summary),
		motion.Reveal{When: open.Get, Then: rows},
	}
}

func settingsGeneral(cx *core.Scope, app *state.AppState) core.Node {
	return core.Group{
		motion.FormSection{
			TitleFunc: sectionTitle(cx, locales.SettingsGeneral),
			Children: append([]core.Node{
				settingItem(cx, app, "general.language", motion.FormRow{
					TitleFunc: func() string { return locales.Language(cx) },
					Control: motion.Select[string]{
						TestID:   "settings-language-select",
						Value:    app.LanguagePref.Get,
						OnChange: func(v string) { _ = app.LanguagePref.Set(v) },
						Options: []ui.Option[string]{
							{Value: "", LabelFunc: func() string { return locales.LanguageSystem(cx) }},
							{Value: "en", Label: "English"},
							{Value: "zh-Hans", Label: "简体中文"},
							{Value: "ja", Label: "日本語"},
						},
					},
				}),
				settingItem(cx, app, "general.translate-replies", motion.FormRow{
					TitleFunc:  func() string { return locales.SettingsTranslateReplies(cx) },
					DetailFunc: func() string { return locales.SettingsTranslateRepliesDetail(cx) },
					Control: motion.Switch{
						TestID:   "settings-translate-replies",
						Checked:  app.TranslateReplies.Get,
						OnChange: func(v bool) { _ = app.TranslateReplies.Set(v) },
					},
				}),
				settingItem(cx, app, "general.translate-into", motion.FormRow{
					TitleFunc: func() string { return locales.SettingsTranslateInto(cx) },
					Control: motion.Select[string]{
						TestID:     "settings-translate-into",
						LabelFunc:  func() string { return locales.SettingsTranslateInto(cx) },
						Searchable: true,
						Value:      app.TranslateInto.Get,
						OnChange:   func(v string) { _ = app.TranslateInto.Set(v) },
						OptionsFunc: func() []ui.Option[string] {
							opts := []ui.Option[string]{{Label: locales.SettingsTranslateIntoApp(cx)}}
							for _, l := range state.TranslationLanguages {
								opts = append(opts, ui.Option[string]{TestID: "settings-translate-into-" + l.Tag, Value: l.Tag, Label: l.Name})
							}
							return opts
						},
					},
				}),
				settingItem(cx, app, "general.translate-both", motion.FormRow{
					TitleFunc: func() string { return locales.SettingsTranslateBoth(cx) },
					Control: motion.Switch{
						TestID:   "settings-translate-both",
						Checked:  app.TranslateBoth.Get,
						OnChange: func(v bool) { _ = app.TranslateBoth.Set(v) },
					},
				}),
				browserSearchRow(cx, app),
				settingsAtComputer(cx, settingItem(cx, app, "general.enter-to-send", motion.FormRow{
					TitleFunc: func() string { return locales.SettingsEnterToSend(cx) },
					DetailFunc: func() string {
						if app.EnterToSend.Get() {
							return locales.SettingsEnterToSendDetail(cx)
						}
						return locales.SettingsEnterToSendOffDetail(cx, cx.KeyLabel("mod+enter"))
					},
					Control: motion.Switch{
						Checked:  app.EnterToSend.Get,
						OnChange: func(v bool) { _ = app.EnterToSend.Set(v) },
					},
				})),
			}, launchAtLoginRows(cx, app)...),
		},
		hostSettings(cx, app, motion.FormSection{
			// These belong to the active host's daemon, the rest of the page to this app.
			TitleFunc: func() string {
				if app.MultiHost() {
					return app.ActiveHostName()
				}
				return ""
			},
			Children: []core.Node{
				settingsOptions(cx, app, "settings-automation", lucide.Workflow, locales.SettingsSessionAutomation,
					[]string{"general.terminal-hooks", "general.usage-limit-auto-resume", "general.failed-checks", "general.review-auto-send", "general.archive-finished"},
					func(cfg protocol.DaemonConfig) []bool {
						on := []bool{cfg.EnableTerminalAgentHooks, cfg.UsageLimitAutoResume, cfg.Review.AutoSend}
						if app.ServerInfo.Get().Features.SendFailedChecks {
							on = append(on, cfg.SendFailedChecks)
						}
						if app.ServerInfo.Get().Features.ArchiveFinished {
							delay, _ := cfg.ArchiveFinishedDelay()
							on = append(on, delay > 0)
						}
						return on
					},
					func(cx *core.Scope) core.Node {
						return core.Group{
							settingItem(cx, app, "general.terminal-hooks", motion.FormRow{
								TitleFunc: func() string { return locales.SettingsTerminalHooks(cx) },
								DetailFunc: func() string {
									if failed := app.DaemonConfig.Get().TerminalAgentHooksError; failed != "" {
										return locales.SettingsTerminalHooksFailed(cx, failed)
									}
									return locales.SettingsTerminalHooksDetail(cx)
								},
								Control: motion.Switch{
									TestID:  "settings-terminal-hooks-switch",
									Checked: func() bool { return app.DaemonConfig.Get().EnableTerminalAgentHooks },
									OnChange: func(v bool) {
										if app.Client() == nil {
											return
										}
										app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.EnableTerminalAgentHooks = v }, nil)
									},
								},
							}),
							settingItem(cx, app, "general.usage-limit-auto-resume", motion.FormRow{
								TitleFunc:  func() string { return locales.SettingsUsageLimitAutoResume(cx) },
								DetailFunc: func() string { return locales.SettingsUsageLimitAutoResumeDetail(cx) },
								Control: motion.Switch{
									TestID:  "settings-usage-limit-auto-resume-switch",
									Checked: func() bool { return app.DaemonConfig.Get().UsageLimitAutoResume },
									OnChange: func(v bool) {
										if app.Client() == nil {
											return
										}
										app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.UsageLimitAutoResume = v }, nil)
									},
								},
							}),
							core.Show{When: func() bool { return app.ServerInfo.Get().Features.SendFailedChecks }, Then: func(cx *core.Scope) core.Node {
								return settingItem(cx, app, "general.failed-checks", motion.FormRow{
									TitleFunc:  func() string { return locales.SettingsFailedChecks(cx) },
									DetailFunc: func() string { return locales.SettingsFailedChecksDetail(cx) },
									Control: motion.Switch{
										TestID:  "settings-failed-checks-switch",
										Checked: func() bool { return app.DaemonConfig.Get().SendFailedChecks },
										OnChange: func(v bool) {
											if app.Client() == nil {
												return
											}
											app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.SendFailedChecks = v }, nil)
										},
									},
								})
							}},
							settingItem(cx, app, "general.review-auto-send", motion.FormRow{
								TitleFunc:  func() string { return locales.SettingsReviewAutoSend(cx) },
								DetailFunc: func() string { return locales.SettingsReviewAutoSendDetail(cx) },
								Control: motion.Switch{
									TestID:  "settings-review-auto-send-switch",
									Checked: func() bool { return app.DaemonConfig.Get().Review.AutoSend },
									OnChange: func(v bool) {
										if app.Client() == nil {
											return
										}
										app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.Review.AutoSend = v }, nil)
									},
								},
							}),
							core.Show{When: func() bool { return app.ServerInfo.Get().Features.ArchiveFinished }, Then: func(cx *core.Scope) core.Node { return archiveFinished(cx, app) }},
						}
					}),
				settingsOptions(cx, app, "settings-control", lucide.ShieldCheck, locales.SettingsComputerAccess,
					[]string{"general.browser-tools", "general.browser-on-host", "general.remote-desktop", "general.remote-desktop-locks-again", "general.session-computer-use", "general.computer-use-asks"},
					func(cfg protocol.DaemonConfig) []bool {
						return []bool{cfg.BrowserTools, cfg.BrowserTools && cfg.BrowserOnHost, cfg.RemoteDesktop, cfg.SessionComputerUse, cfg.ComputerUseAsks}
					},
					func(cx *core.Scope) core.Node {
						return core.Group{
							settingItem(cx, app, "general.browser-tools", motion.FormRow{
								TitleFunc:  func() string { return locales.SettingsBrowserTools(cx) },
								DetailFunc: func() string { return locales.SettingsBrowserToolsDetail(cx) },
								Control: motion.Switch{
									TestID:  "settings-browser-tools-switch",
									Checked: func() bool { return app.DaemonConfig.Get().BrowserTools },
									OnChange: func(v bool) {
										if app.Client() == nil {
											return
										}
										app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.BrowserTools = v }, nil)
									},
								},
							}),
							hostBrowserSettings(cx, app),
							remoteDesktopSettings(cx, app),
						}
					}),
			},
		}),
		// The store updates the app on a phone and a tablet, and About has its version.
		core.Show{When: func() bool { return !SettingsOnTouch(cx) }, Then: func(cx *core.Scope) core.Node {
			return motion.FormSection{
				TitleFunc: func() string { return locales.SettingsUpdatesTitle(cx) },
				Children: []core.Node{
					settingItem(cx, app, "updates.check", motion.FormRow{
						TitleFunc: func() string {
							if app.LocalRevision() != "" {
								return core.App().Name + " · " + appVersion(cx, app)
							}
							return locales.SettingsUpToDate(cx, core.App().Name, appVersion(cx, app))
						},
						Control: motion.Action{
							TestID:   "settings-check-updates",
							TextFunc: func() string { return locales.SettingsCheckUpdates(cx) },
							Icon:     lucide.RefreshCw,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress:  func() { updater.Check(cx) },
						},
					}),
					updateModeRow(cx, app),
					updateChannelRow(cx, app),
				},
			}
		}},
		crashReportsSection(cx, app),
		keptConversationsSection(cx, app),
	}
}

// settingsAbout is Settings → About: the app's version, what changed, the welcome tour and the open-source licenses of what the app is built from.
func settingsAbout(cx *core.Scope, app *state.AppState) core.Node {
	noticesOpen := core.NewSignal(cx, false)
	return core.Group{motion.FormSection{
		TitleFunc: func() string { return locales.ShellAboutKaji(cx, core.App().Name) },
		Children: []core.Node{
			settingItem(cx, app, "about.version", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsVersion(cx) },
				Value:     func() string { return appVersion(cx, app) },
			}),
			localUpdateRow(cx, app),
			settingItem(cx, app, "about.whats-new", motion.FormRow{
				TitleFunc: func() string { return locales.ShellWhatsNew(cx) },
				Control: motion.Action{
					TestID:   "settings-whats-new",
					TextFunc: func() string { return locales.ShellOpen(cx) },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress:  func() { app.Shell.ChangelogOpen.Set(true) },
				},
			}),
			settingItem(cx, app, "about.report", motion.FormRow{
				TitleFunc: func() string { return locales.ReportProblem(cx) },
				Control: motion.Action{
					TestID:   "settings-report-problem",
					TextFunc: func() string { return locales.ReportProblemOpen(cx) },
					Icon:     lucide.ExternalLink,
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress:  app.ReportProblem,
				},
			}),
			settingItem(cx, app, "about.onboarding", motion.FormRow{
				TitleFunc: func() string { return locales.ShellOnboardWelcome(cx, core.App().Name) },
				Control: motion.Action{
					TestID:   "settings-onboarding",
					TextFunc: func() string { return locales.ShellOpen(cx) },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress: func() {
						app.Shell.OnboardingStep.Set(state.OnboardingAppearance)
						app.Shell.OnboardingOpen.Set(true)
					},
				},
			}),
			// The notices nsgo build collects; a development build has none.
			core.Show{
				When: func() bool { return core.ThirdPartyNotices() != "" },
				Then: func(cx *core.Scope) core.Node {
					return settingItem(cx, app, "about.licenses", motion.FormRow{
						TitleFunc: func() string { return locales.SettingsLicenses(cx) },
						Control: motion.Action{
							TestID:   "settings-licenses",
							TextFunc: func() string { return locales.ShellOpen(cx) },
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress:  func() { noticesOpen.Set(true) },
						},
					})
				},
			},
		},
	}, motion.Dialog{
		TestID:       "settings-licenses-dialog",
		Open:         noticesOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) { noticesOpen.Set(open) },
		TitleFunc:    func() string { return locales.SettingsLicenses(cx) },
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(480)},
				Children: []core.Node{
					core.Text{Content: core.ThirdPartyNotices(), Style: core.Style{FontFamily: ui.Mono, FontSize: 11}},
				},
			},
		},
	}}
}

// appVersion is the version nsgo.yaml gives the app, marked as a development build unless nsgo build made it.
func appVersion(cx *core.Scope, app *state.AppState) string {
	if rev := app.LocalRevision(); rev != "" {
		return locales.SettingsVersionDevelopment(cx, rev[:min(10, len(rev))])
	}
	v := cmp.Or(state.AppVersion(), "—")
	if core.App().Development {
		return locales.SettingsVersionDevelopment(cx, v)
	}
	return v
}

// settingsAppearance is Settings → Appearance: sizes, fonts and the workspace tab row, light or dark with the color schemes, and how the chat shows a session's work.
func settingsAppearance(cx *core.Scope, app *state.AppState) core.Node {
	return core.Group{settingsAppearanceForm(cx, app), motion.FormSection{
		TitleFunc: func() string { return locales.ShellThemes(cx) },
		Children: []core.Node{
			settingItem(cx, app, "appearance.color-theme", core.View{Style: core.Style{Padding: core.All(12)}, Children: []core.Node{shellkit.ThemePicker(cx, app)}}),
		},
	}, settingsAtComputer(cx, settingsTerminal(cx, app)), settingsTerminalProfiles(cx, app), settingsBesideList(cx, settingsChatDisplay(cx, app))}
}

func settingsAppearanceForm(cx *core.Scope, app *state.AppState) core.Node {
	return motion.FormSection{
		TitleFunc: sectionTitle(cx, locales.SettingsAppearance),
		Children: []core.Node{
			DockIconPicker(cx, app),
			dockRow(cx, app),
			core.Show{
				When: func() bool { return len(theme.PluginThemeChoices(app.Plugins.Get())) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return settingItem(cx, app, "appearance.plugin-theme", motion.FormRow{
						TitleFunc: func() string { return locales.PluginsColorTheme(cx) },
						Control: motion.Select[string]{
							TestID:   "settings-plugin-theme-select",
							Value:    app.PluginTheme.Get,
							OnChange: func(v string) { _ = app.PluginTheme.Set(v) },
							OptionsFunc: func() []ui.Option[string] {
								opts := []ui.Option[string]{{Value: "", Label: locales.PluginsColorThemeDefault(cx)}}
								for _, c := range theme.PluginThemeChoices(app.Plugins.Get()) {
									opts = append(opts, ui.Option[string]{Value: c.Value, Label: c.Label})
								}
								return opts
							},
						},
					})
				},
			},
			settingItem(cx, app, "appearance.interface-size", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsInterfaceSize(cx) },
				Control: motion.Select[int]{
					TestID:   "settings-interface-size",
					Value:    app.InterfaceSize.Get,
					OnChange: func(v int) { _ = app.InterfaceSize.Set(v) },
					Options:  pointSizes(state.InterfaceSizes),
				},
			}),
			settingItem(cx, app, "appearance.code-size", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsCodeSize(cx) },
				Control: motion.Select[int]{
					Value:    app.CodeSize.Get,
					OnChange: func(v int) { _ = app.CodeSize.Set(v) },
					Options:  pointSizes(state.CodeSizes),
				},
			}),
			interfaceFontRow(cx, app),
			codeFontRow(cx, app),
			settingsBesideList(cx, settingItem(cx, app, "appearance.chat-width", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsChatWidth(cx) },
				Control: motion.Select[string]{
					TestID:   "settings-chat-width",
					Value:    app.Chat.Width.Get,
					OnChange: func(v string) { _ = app.Chat.Width.Set(v) },
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: state.ChatWidthStandard, Label: locales.SettingsChatWidthStandard(cx)},
							{Value: state.ChatWidthWide, Label: locales.SettingsChatWidthWide(cx)},
							{Value: state.ChatWidthFull, Label: locales.SettingsChatWidthFull(cx)},
						}
					},
				},
			})),
			core.Show{When: func() bool { return pet.Available(cx) }, Then: func(cx *core.Scope) core.Node {
				return settingItem(cx, app, "appearance.desktop-pet", petSetting(cx, app))
			}},
			settingsBesideList(cx, settingItem(cx, app, "appearance.tools", toolsSetting(cx, app))),
			settingsBesideList(cx, settingItem(cx, app, "appearance.workspace-tabs", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsShowWorkspaceTabs(cx) },
				Control: motion.Switch{
					TestID:    "settings-show-workspace-tabs",
					LabelFunc: func() string { return locales.SettingsShowWorkspaceTabs(cx) },
					Checked:   app.ShowWorkspaceTabs.Get,
					OnChange:  func(on bool) { _ = app.ShowWorkspaceTabs.Set(on) },
				},
			})),
		},
	}
}

// settingsFields sets fields and buttons side by side, or under each other on a phone.
func settingsFields(cx *core.Scope, align core.Align) core.Style {
	if motion.Look.Use(cx) != nil {
		return core.Style{Gap: 8}
	}
	return core.Style{Direction: core.Row, AlignItems: align, Gap: 8}
}

// settingsBesideList is node, or nothing on a phone, where a workspace has no row of tabs, and a conversation is as wide as the screen, always folds its finished turns and has no outline.
func settingsBesideList(cx *core.Scope, node core.Node) core.Node {
	if motion.Look.Use(cx) != nil {
		return nil
	}
	return node
}

// SettingsOnTouch reports whether the app runs on a phone or tablet (tracked).
func SettingsOnTouch(cx *core.Scope) bool {
	layout := Pages.Use(cx)
	return layout != nil && layout.Touch(cx)
}

// settingsAtComputer is node, or nothing on a phone or tablet: pairing another device and copying folders between typed paths are done at the computer, and Return on a touch keyboard always starts a new line.
func settingsAtComputer(cx *core.Scope, node core.Node) core.Node {
	if SettingsOnTouch(cx) {
		return nil
	}
	return node
}

func settingsHosts(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	syncSrc := core.NewSignal(cx, "")
	syncDst := core.NewSignal(cx, "")
	syncHost := core.NewSignal(cx, "")
	syncStatus := core.NewSignal(cx, "")
	removing := core.NewSignal[*settingsQuestion](cx, nil)
	remove := func(h state.HostEntry) {
		q := settingsQuestion{Title: locales.HostRemoveTitle(cx, h.Name), Text: locales.HostRemoveText(cx), Action: locales.HostRemove(cx), Go: func() { app.RemoveHost(h.ID) }}
		if h.Transport == "" && (h.Token != "" || h.HasCredential) {
			q.Text = locales.HostRemovePairedText(cx)
		}
		removing.Set(&q)
	}

	runDirSync := func(direction string) {
		cl := app.AskedClient()
		src := strings.TrimSpace(syncSrc.GetUntracked())
		dst := strings.TrimSpace(syncDst.GetUntracked())
		if cl == nil || src == "" || dst == "" {
			return
		}
		hostID := strings.TrimSpace(syncHost.GetUntracked())
		syncStatus.Set(locales.DirSyncSyncing(cx))
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			res, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{
				SourceDir:    src,
				TargetDir:    dst,
				TargetHostID: hostID,
				Direction:    direction,
			})
			app.Scope.Post(func() {
				if err != nil {
					syncStatus.Set(locales.DirSyncFailed(cx, app.UserError(err)))
					return
				}
				syncStatus.Set(locales.DirSyncSummary(cx, strconv.Itoa(len(res.Copied)), strconv.Itoa(len(res.Updated)), strconv.Itoa(len(res.Deleted)), strconv.Itoa(res.Skipped+len(res.LeftOut))))
			})
		}()
	}

	var hostIdx *settingsdata.HostListIndex
	if Pages.Use(cx) != nil && motion.Look.Use(cx) != nil {
		hostIdx = settingsdata.NewHostListIndex(cx, app)
	}
	return core.Group{
		settingItem(cx, app, "hosts.nodes", NodesDashboard(cx, app, false)),
		motion.FormSection{
			TitleFunc: sectionTitle(cx, locales.SettingsHosts),
			Children: []core.Node{
				core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID },
					func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
						h := item()
						if hostIdx != nil {
							// A phone's row opens the computer's own page, which has room for what the row's buttons do.
							return settingItem(cx, app, state.HostSettingID(state.SettingsHosts, h.ID), Pages.Use(cx).Host(cx, app, hostIdx, item))
						}
						return settingItem(cx, app, state.HostSettingID(state.SettingsHosts, h.ID), motion.FormRow{
							TitleFunc:  func() string { return item().Name },
							DetailFunc: func() string { return item().Address() },
							Control: core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Show{
										When: func() bool { return app.ActiveHostID.Get() == h.ID },
										Then: func(cx *core.Scope) core.Node {
											return motion.State{TextFunc: func() string {
												switch app.ConnStatus.Get() {
												case "connected":
													return locales.HostConnected(cx)
												case "connecting":
													return locales.HostConnecting(cx)
												case "error":
													return locales.HostError(cx)
												}
												return locales.HostDisconnected(cx)
											}}
										},
										Else: func(cx *core.Scope) core.Node {
											return motion.Action{
												TextFunc: func() string { return locales.HostConnect(cx) },
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress: func() {
													h := item()
													go app.ConnectHost(h)
												},
											}
										},
									},
									core.Show{
										When: func() bool { return item().Transport == state.HostTransportSSH },
										Then: func(cx *core.Scope) core.Node {
											return motion.IconButton{
												TestID:    "host-ssh-setup-" + h.ID,
												Icon:      lucide.Download,
												Size:      24,
												LabelFunc: func() string { return locales.HostSetupInstall(cx) },
												OnPress:   func() { app.OpenSSHSetup(h.ID) },
											}
										},
									},
									core.Show{
										When: func() bool { return !item().IsLocal },
										Then: func(cx *core.Scope) core.Node {
											return motion.IconButton{
												TestID:    "host-remove-" + h.ID,
												Icon:      lucide.Trash,
												Size:      24,
												LabelFunc: func() string { return locales.HostRemove(cx) },
												OnPress:   func() { remove(item()) },
											}
										},
									},
								},
							},
						})
					}),
				// Each row is the action itself, as a phone's settings row is, rather than a title beside a button saying it again.
				settingItem(cx, app, "hosts.add", motion.FormRow{
					TestID:    "settings-add-host",
					Icon:      lucide.Server,
					TitleFunc: func() string { return locales.HostAdd(cx) },
					OnPress:   app.OpenAddHost,
				}),
				settingsAtComputer(cx, settingItem(cx, app, "hosts.pair", motion.FormRow{
					TestID:     "settings-pair",
					Icon:       lucide.QrCode,
					TitleFunc:  func() string { return locales.HostPair(cx) },
					DetailFunc: func() string { return locales.HostPairSubtitle(cx) },
					OnPress:    func() { app.PairDialogOpen.Set(true) },
				})),
				core.Show{When: func() bool { return app.ServerInfo.Get().Features.Addresses }, Then: func(cx *core.Scope) core.Node {
					return hostValues{app, []core.Node{settingItem(cx, app, "hosts.addresses", addressesRow(cx, app))}}
				}},
			},
		},
		settingsAsk(cx, "host-remove-ask", removing),
		core.Show{When: func() bool { return runtime.GOOS != "js" }, Then: func(cx *core.Scope) core.Node {
			return motion.FormSection{Children: []core.Node{core.View{Style: core.Style{Padding: core.All(12)}, Children: []core.Node{
				core.Show{When: func() bool { return app.ActiveHostID.Get() == "local" }, Then: func(cx *core.Scope) core.Node { return shellkit.TailnetPanel(cx, app, true, nil) }, Else: func(cx *core.Scope) core.Node { return shellkit.TailnetPanel(cx, app, false, nil) }},
			}}}}
		}},
		settingsAtComputer(cx, motion.FormSection{
			TitleFunc: func() string { return locales.DirSyncTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "hosts.directory-sync", core.View{
					Style: core.Style{Gap: 8, Padding: core.Symmetric(8, 12)},
					Children: []core.Node{
						core.View{
							Style: settingsFields(cx, core.AlignStretch),
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1},
									Children: []core.Node{
										motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: syncSrc.Get, OnChange: syncSrc.Set, PlaceholderFunc: func() string { return locales.DirSyncLocalPlaceholder(cx) }, LabelFunc: func() string { return locales.DirSyncLocalPlaceholder(cx) }},
									},
								},
								core.View{
									Style: core.Style{FlexGrow: 1},
									Children: []core.Node{
										motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: syncDst.Get, OnChange: syncDst.Set, PlaceholderFunc: func() string { return locales.DirSyncRemotePlaceholder(cx) }, LabelFunc: func() string { return locales.DirSyncRemotePlaceholder(cx) }},
									},
								},
							},
						},
						core.View{
							Style: settingsFields(cx, core.AlignCenter),
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1},
									Children: []core.Node{
										motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: syncHost.Get, OnChange: syncHost.Set, PlaceholderFunc: func() string { return locales.DirSyncHostPlaceholder(cx) }, LabelFunc: func() string { return locales.DirSyncHostPlaceholder(cx) }},
									},
								},
								motion.Action{
									TextFunc: func() string { return locales.DirSyncPush(cx) },
									Variant:  ui.ButtonPrimary,
									Size:     ui.SizeSmall,
									OnPress:  func() { runDirSync("push") },
								},
								motion.Action{
									TextFunc: func() string { return locales.DirSyncPull(cx) },
									Variant:  ui.ButtonSecondary,
									Size:     ui.SizeSmall,
									OnPress:  func() { runDirSync("pull") },
								},
							},
						},
						core.Show{
							When: func() bool { return syncStatus.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									ContentFunc: syncStatus.Get,
									Style:       core.Style{FontSize: 11.5},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
								}
							},
						},
					},
				}),
			},
		}),
	}
}

// providerStatusSlotWidth reserves a consistent trailing badge column width per
// locale so install/detail/config controls align vertically across Ready,
// Not installed, and Disabled rows.
func providerStatusSlotWidth(cx *core.Scope) core.Points {
	switch i18n.Language(cx) {
	case "zh-Hans":
		return 62
	case "ja":
		return 102
	default:
		return 100
	}
}

// OnboardingProviderSettings fits the provider controls into the wizard's narrow page.
func OnboardingProviderSettings(cx *core.Scope, app *state.AppState) core.Node {
	relayInventory.Provide(cx, true)
	return settingsProviders(cx, app)
}

func settingsProviders(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	acpID := core.NewSignal(cx, "")
	acpCmd := core.NewSignal(cx, "")
	editingProv := core.NewSignal(cx, "")
	binOverride := core.NewSignal(cx, "")
	installLog := core.NewSignal(cx, "")
	// installing is the agent whose program the host installs now.
	installing := core.NewSignal(cx, "")
	detailProv := app.ProviderDetails
	cx.Cleanup(func() { detailProv.Set("") })
	compact := compactMemo(cx)
	inventory := func() bool { return relayInventory.Use(cx) }
	acpCatalogOpen := core.NewSignal(cx, false)
	actions := providerActions{
		install: func(pid string) {
			cl, host := app.Client(), app.ActiveHostID.GetUntracked()
			p := app.ProviderByID(pid)
			if p == nil || installing.GetUntracked() != "" {
				return
			}
			if cl == nil {
				app.NotifyError(locales.DaemonNotConnected(cx))
				return
			}
			installing.Set(pid)
			installLog.Set(locales.ProviderInstallRunning(cx, p.InstallCommand) + "\n")
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				out, err := cl.InstallProvider(ctx, pid)
				app.Scope.Post(func() {
					if app.ActiveHostID.GetUntracked() == host {
						installing.Set("")
					}
					if err != nil {
						installLog.Set(out + "\nERROR: " + app.FailureReason(err))
						app.NotifyError(err.Error())
						return
					}
					installLog.Set(out + "\nOK: " + pid)
					app.NotifyInfo(locales.ProviderInstalled(cx, pid))
				})
				app.RefreshAll()
			}()
		},
		editBinary: func(pid string) {
			if editingProv.GetUntracked() == pid {
				editingProv.Set("")
				return
			}
			editingProv.Set(pid)
			binOverride.Set(app.DaemonConfig.GetUntracked().Providers[pid].BinaryPath)
		},
	}

	onHostChange(cx, app, func() {
		editingProv.Set("")
		installing.Set("")
	})
	saveBinaryOverride := func() {
		pid := editingProv.GetUntracked()
		if pid == "" {
			return
		}
		binaryPath := strings.TrimSpace(binOverride.GetUntracked())
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
			// A new map, so the edit does not write into the config the daemon last confirmed.
			cfg.Providers = maps.Clone(cfg.Providers)
			if cfg.Providers == nil {
				cfg.Providers = make(map[string]protocol.ProviderUserConf)
			}
			uc := cfg.Providers[pid]
			uc.BinaryPath = binaryPath
			cfg.Providers[pid] = uc
		}, func(protocol.DaemonConfig) {
			// The user may be at the path of the next agent by then, or have changed this one again.
			if editingProv.GetUntracked() == pid && strings.TrimSpace(binOverride.GetUntracked()) == binaryPath {
				editingProv.Set("")
			}
			app.NotifyInfo(locales.SettingsProviderPathSaved(cx, pid))
			app.RefreshAll()
		})
	}

	addCustomACP := func() {
		cl := app.AskedClient()
		id := strings.TrimSpace(acpID.GetUntracked())
		cmd := strings.TrimSpace(acpCmd.GetUntracked())
		if cl == nil || id == "" || cmd == "" {
			return
		}
		command, args, err := state.ParseCustomACPCommand(cmd)
		if err != nil {
			app.NotifyError(locales.SettingsProviderCustomInvalid(cx, err.Error()))
			return
		}
		// A second provider under an ID takes the place of the first, also of one that comes with Kaji.
		p := core.Untracked(cx, func() *protocol.ProviderSnapshotEntry { return app.ProviderByID(id) })
		if p != nil || slices.ContainsFunc(app.DaemonConfig.GetUntracked().CustomACP, func(c protocol.CustomACPProviderConfig) bool { return c.ID == id }) {
			label := id
			if p != nil {
				label = cmp.Or(p.Label, id)
			}
			app.NotifyError(locales.ShellShortcutTaken(cx, id, label))
			return
		}
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
			// A clipped slice, so the append does not write into the config the daemon last confirmed.
			cfg.CustomACP = append(slices.Clip(cfg.CustomACP), protocol.CustomACPProviderConfig{
				ID:      id,
				Label:   id,
				Command: command,
				Args:    args,
			})
		}, func(protocol.DaemonConfig) {
			// The fields may hold the next agent by then.
			if strings.TrimSpace(acpID.GetUntracked()) == id && strings.TrimSpace(acpCmd.GetUntracked()) == cmd {
				acpID.Set("")
				acpCmd.Set("")
			}
			app.NotifyInfo(locales.ProviderCustomAdded(cx, id))
			app.RefreshAll()
		})
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: sectionTitle(cx, locales.SettingsProviders),
			Children: []core.Node{
				agentUpdates(cx, app),
				core.Show{When: compact.Get, Then: func(cx *core.Scope) core.Node {
					return core.Each(app.Providers.Get, func(p protocol.ProviderSnapshotEntry) string { return p.Provider }, func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
						return Pages.Use(cx).Provider(cx, item, func() { detailProv.Set(item().Provider) })
					})
				}, Else: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 8, MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
						if inventory() {
							return core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter}
						}
						return core.Style{}
					}, Children: []core.Node{
						core.Each(app.Providers.Get, func(p protocol.ProviderSnapshotEntry) string { return p.Provider },
							func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
								p := item()
								statusBadgeStyle := core.Style{
									Width:          core.Pct(100),
									AlignSelf:      core.AlignStretch,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									TextAlign:      core.TextAlignRight,
								}
								detail := func() string {
									p := item()
									if p.BinaryPath == "" {
										return p.Description
									}
									if p.Version != "" {
										return tildePath(p.BinaryPath) + " · " + p.Version
									}
									return tildePath(p.BinaryPath)
								}
								updateBadge := core.Show{
									When: func() bool { return item().UpdateAvailable },
									Then: func(cx *core.Scope) core.Node {
										return motion.State{TextFunc: func() string { return locales.ProviderUpdateBadge(cx) }, Variant: ui.BadgeWarn}
									},
								}
								installBtn := core.Show{
									When: func() bool {
										return item().InstallCommand != ""
									},
									Then: func(cx *core.Scope) core.Node {
										return motion.Action{
											TestID:   "provider-install-" + p.Provider,
											TextFunc: func() string { return locales.ProviderInstallRun(cx) },
											Variant:  ui.ButtonOutline,
											Size:     ui.SizeSmall,
											Busy:     func() bool { return installing.Get() == p.Provider },
											Disabled: func() bool { return installing.Get() != "" },
											OnPress:  func() { actions.install(item().Provider) },
										}
									},
								}
								detailBtn := motion.IconButton{
									TestID:    "provider-detail-" + p.Provider,
									Icon:      lucide.SlidersHorizontal,
									Size:      24,
									LabelFunc: func() string { return locales.ProviderDetails(cx) },
									OnPress:   func() { detailProv.Set(p.Provider) },
								}
								configBtn := motion.IconButton{
									TestID:    "provider-config-" + p.Provider,
									Icon:      lucide.Settings,
									Size:      24,
									LabelFunc: func() string { return locales.ProviderCustomBinary(cx) },
									OnPress:   func() { actions.editBinary(p.Provider) },
								}
								if p.NeedsNoProgram() {
									configBtn.LabelFunc = func() string {
										if p.IsNSGoBot() {
											return locales.NsgoBotConnection(cx)
										}
										return locales.KajiAgentService(cx)
									}
									configBtn.OnPress = func() { detailProv.Set(p.Provider) }
								}
								statusSlot := core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:          core.Pt(providerStatusSlotWidth(cx)),
											FlexShrink:     core.NoShrink,
											AlignItems:     core.AlignStretch,
											JustifyContent: core.JustifyCenter,
										}
									},
									Children: []core.Node{
										core.Show{
											When: func() bool { return !item().Enabled },
											Then: func(cx *core.Scope) core.Node {
												return motion.State{
													TestID:   "provider-disabled-" + item().Provider,
													TextFunc: func() string { return locales.ProviderDisabledBadge(cx) },
													Style:    statusBadgeStyle,
												}
											},
											Else: func(cx *core.Scope) core.Node {
												return motion.State{
													TestID: "provider-status-" + p.Provider,
													TextFunc: func() string {
														return settingsdata.ProviderStatusBadge(cx, item())
													},
													Style: statusBadgeStyle,
												}
											},
										},
									},
								}
								leading := core.View{
									Style:    core.Style{Width: core.Pt(24), Height: core.Pt(24), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
									Children: []core.Node{theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 18, TestID: "provider-icon-" + p.Provider}},
								}
								return core.View{
									TestID: "provider-row-" + p.Provider,
									StyleFunc: func() core.Style {
										if inventory() {
											return core.Style{Width: core.Pct(46), MaxWidth: core.Pt(164), MinWidth: core.Pt(122)}
										}
										return core.Style{}
									},
									Children: []core.Node{
										core.Show{
											When: inventory,
											Then: func(cx *core.Scope) core.Node {
												return motion.Button{TestID: "provider-detail-" + p.Provider, Label: p.Label, OnPress: func(core.PressEvent) { detailProv.Set(p.Provider) },
													Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.Symmetric(10, 4), CornerRadius: 18, BorderWidth: 1, Hover: &core.Style{Background: core.RGBA(0x61dfce, .2)}},
													StyleFunc: func() core.Style {
														tint := colors.Muted()
														if item().Enabled && item().Status == protocol.ProviderStatusReady {
															tint = colors.Accent()
														}
														return core.Style{BorderColor: ui.Alpha(tint, .52), Gradients: []core.Gradient{core.RadialGradient(ui.Alpha(tint, .27), core.Transparent)}}
													}, Children: []core.Node{
														core.View{Style: core.Style{Width: core.Pt(48), Height: core.Pt(48), CornerRadius: 24, BorderColor: motion.Gilt(), BorderWidth: 1.5, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: motion.Deep()}, Children: []core.Node{theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 28, TestID: "provider-icon-" + p.Provider}}},
														core.Text{Content: p.Label, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, MaxWidth: core.Pct(100)}, StyleFunc: theme.Colored(colors.Text)},
														statusSlot, updateBadge,
													}}
											},
											Else: func(cx *core.Scope) core.Node {
												return motion.FormRow{
													Leading:    leading,
													TitleFunc:  func() string { return item().Label },
													DetailFunc: detail,
													Control: core.View{
														Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
														Children: []core.Node{updateBadge, installBtn, detailBtn, configBtn, statusSlot},
													},
												}
											},
										},
									},
								}
							})}}
				}},
				// Custom binary path override editor
				motion.Reveal{
					When: func() bool { return editingProv.Get() != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							// The row wraps on a phone, so the path gets the full width and the buttons sit under it.
							Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(260)},
									Children: []core.Node{
										motion.Input{
											NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
											TestID:          "provider-binary-input",
											Value:           binOverride.Get,
											OnChange:        binOverride.Set,
											PlaceholderFunc: func() string { return locales.ProviderCustomBinary(cx) + " (" + editingProv.Get() + ")" },
											LabelFunc:       func() string { return locales.ProviderCustomBinary(cx) },
										},
									},
								},
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
									Children: []core.Node{
										motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { editingProv.Set("") }},
										motion.Action{TestID: "provider-binary-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: saveBinaryOverride},
									},
								},
							},
						}
					},
				},
				// Live install / update output box
				core.Show{
					When: func() bool { return strings.TrimSpace(installLog.Get()) != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Padding: core.All(12), Gap: 4},
							Children: []core.Node{
								theme.Textf(func() string { return locales.ProviderInstallOutput(cx) }, 12, ui.Medium, colors.Muted),
								core.Scroll{
									Style:     core.Style{MaxHeight: core.Pt(140), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
									StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
									Children:  []core.Node{core.Text{ContentFunc: installLog.Get, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}}},
								},
							},
						}
					},
				},
			},
		},
		motion.FormSection{
			TitleFunc: func() string { return locales.SettingsProviderCustom(cx) },
			Children: []core.Node{
				motion.FormRow{
					TitleFunc: func() string { return locales.SettingsAcpProviderId(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: acpID.Get, OnChange: acpID.Set, Placeholder: "e.g. my-agent", LabelFunc: func() string { return locales.SettingsAcpProviderId(cx) }}},
					},
				},
				motion.FormRow{
					TitleFunc: func() string { return locales.SettingsAcpCommand(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Value: acpCmd.Get, OnChange: acpCmd.Set, Placeholder: "e.g. my-agent --acp", LabelFunc: func() string { return locales.SettingsAcpCommand(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{TestID: "acp-catalog-open", Icon: lucide.LayoutGrid, TextFunc: func() string { return locales.AcpCatalogTitle(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { acpCatalogOpen.Set(true) }},
						motion.Action{TextFunc: func() string { return locales.ActionCreate(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: addCustomACP},
					},
				},
			},
		},
		providerDetailDialog(cx, app, detailProv, actions),
		acpCatalogDialog(cx, app, acpCatalogOpen, detailProv.Set),
	}
}

// settingsModels is Settings → Sessions → Models & permissions: the reviewer of tool requests in auto permission mode, the backup models, the turn and cost limits, auto-compact and the model of one-shot metadata generations.
func settingsModels(cx *core.Scope, app *state.AppState) core.Node {
	return hostSettings(cx, app,
		settingsAutoReview(cx, app),
		settingsBackupModels(cx, app),
		settingsLimits(cx, app),
		settingsAutoCompact(cx, app),
		settingsMetadataGeneration(cx, app),
	)
}

// settingsShortcuts lists every keyboard action with its key under where the key works, and lets the user record a new key, unassign it or reset it (Paseo keyboard/shortcut-override-store.ts).
func settingsShortcuts(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	sectionsOut := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
			Children: []core.Node{
				motion.Action{
					TestID:   "shortcuts-reset-all",
					TextFunc: func() string { return locales.ShellResetAll(cx) },
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					Disabled: func() bool { return len(sh.ShortcutOverrides.Get()) == 0 },
					OnPress:  sh.ResetAllShortcuts,
				},
			},
		},
	}
	for _, scope := range state.ShortcutScopes {
		var rows []core.Node
		for _, a := range state.ShortcutActions {
			if a.Scope == scope {
				rows = append(rows, shortcutRow(cx, app, a.ID, colors))
			}
		}
		if len(rows) == 0 {
			continue
		}
		if scope == state.ScopeSystem {
			rows = append(rows, core.Each(sh.PromptKeyIDs, func(id string) string { return id }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
				id := core.Untracked(cx, item)
				return PromptKeyRow(cx, app, id, func() string { return app.Prompts.KeyTitle(id) })
			}))
		}
		sectionsOut = append(sectionsOut, motion.FormSection{
			TestID:    "shortcut-scope-" + scope.String(),
			TitleFunc: func() string { return shortcuts.ScopeLabel(cx, scope) },
			Children:  rows,
		})
	}
	return core.View{TestID: "settings-shortcuts", Style: core.Style{Gap: 16}, Children: sectionsOut}
}

// QuickTaskKeyRow edits the same system shortcut as the Shortcuts section in Settings.
func QuickTaskKeyRow(cx *core.Scope, app *state.AppState) core.Node {
	return shortcutRowNamed(cx, app, state.ActionQuickTask, func() string { return locales.FocusGlobalKey(cx) }, ui.ColorsOf(cx))
}

// PromptKeyRow is the row of the key that opens a saved prompt from any app, which has none until the user records one. id is the prompt's state.PromptKeyID.
func PromptKeyRow(cx *core.Scope, app *state.AppState, id string, title func() string) core.Node {
	return shortcutRowNamed(cx, app, id, title, ui.ColorsOf(cx))
}

func shortcutRow(cx *core.Scope, app *state.AppState, id string, colors ui.Colors) core.Node {
	return shortcutRowNamed(cx, app, id, func() string { return shortcuts.Label(cx, id) }, colors)
}

func shortcutRowNamed(cx *core.Scope, app *state.AppState, id string, title func() string, colors ui.Colors) core.Node {
	sh := app.Shell
	recording := func() bool { return sh.ShortcutCapture.Get() == id }
	recorder := &core.Ref{}
	var below core.Node
	if a, _ := state.ShortcutActionByID(id); a.Scope == state.ScopeSystem {
		problem := func() string { return systemShortcutProblem(cx, app, id) }
		below = core.Show{When: func() bool { return problem() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "shortcut-problem-" + id, Children: []core.Node{theme.Textf(problem, 12, ui.Regular, colors.Danger)}}
		}}
	}
	return motion.FormRow{
		TitleFunc: title,
		Below:     below,
		Control: core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
			Children: []core.Node{
				core.View{
					TestID:    "shortcut-key-" + id,
					Ref:       recorder,
					Focusable: func() bool { return true },
					OnKeyDown: func(ev core.KeyEvent) bool {
						if !recording() {
							return false
						}
						if ev.Key == "escape" && ev.Modifiers == (core.Modifiers{}) {
							sh.ShortcutCapture.Set("")
							return true
						}
						combo := state.ComboFromKeyEvent(ev, cx.Env().AppleKeys())
						if combo == "" {
							return true
						}
						if a, _ := state.ShortcutActionByID(id); !a.Scope.Allows(combo) {
							if a.Scope == state.ScopeSystem {
								key := "mod+alt+" + combo[strings.LastIndex(combo, "+")+1:]
								app.NotifyError(locales.ShellShortcutNeedsTwoModifiers(cx, shortcuts.Display(cx, combo), shortcuts.Display(cx, key)))
							} else {
								app.NotifyError(locales.ShellShortcutNeedsModifier(cx, shortcuts.Display(cx, combo), shortcuts.Display(cx, "mod+"+combo)))
							}
							return true
						}
						if other := sh.ShortcutConflict(id, combo); other != "" {
							app.NotifyError(locales.ShellShortcutTaken(cx, shortcuts.Display(cx, combo), shortcuts.Label(cx, other)))
							return true
						}
						sh.SetShortcut(id, combo)
						sh.ShortcutCapture.Set("")
						return true
					},
					OnBlur: func() {
						if recording() {
							sh.ShortcutCapture.Set("")
						}
					},
					Style: core.Style{MinWidth: core.Pt(96), Padding: core.Symmetric(3, 8), CornerRadius: 6, BorderWidth: 1, AlignItems: core.AlignCenter},
					StyleFunc: func() core.Style {
						if recording() {
							return core.Style{BorderColor: colors.Accent(), Background: colors.Now().Selection}
						}
						return core.Style{BorderColor: colors.Line(), Background: colors.Inset()}
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								if recording() {
									return locales.ShellPressKeys(cx)
								}
								if label := shortcuts.Display(cx, sh.ShortcutCombo(id)); label != "" {
									return label
								}
								return locales.ShellUnassigned(cx)
							},
							MaxLines:  1,
							Style:     core.Style{FontSize: 12, FontFamily: ui.Mono},
							StyleFunc: theme.Colored(colors.Text),
						},
					},
				},
				motion.IconButton{
					TestID:    "shortcut-record-" + id,
					Icon:      lucide.Keyboard,
					Size:      26,
					LabelFunc: func() string { return locales.ShellRecordShortcut(cx) },
					OnPress: func() {
						sh.ShortcutCapture.Set(id)
						cx.Post(recorder.Focus)
					},
				},
				motion.IconButton{
					TestID:    "shortcut-unassign-" + id,
					Icon:      lucide.CircleSlash,
					Size:      26,
					LabelFunc: func() string { return locales.ShellUnassign(cx) },
					Disabled:  func() bool { return sh.ShortcutCombo(id) == "" },
					OnPress:   func() { sh.SetShortcut(id, "") },
				},
				motion.IconButton{
					TestID:    "shortcut-reset-" + id,
					Icon:      lucide.RotateCcw,
					Size:      26,
					LabelFunc: func() string { return locales.ShellResetShortcut(cx) },
					Disabled:  func() bool { return !sh.IsShortcutOverridden(id) },
					OnPress:   func() { sh.ResetShortcut(id) },
				},
			},
		},
	}
}

// --- Shared screen chrome helpers ---

// ScreenHeader is a page's header: the phone's in the compact layout and otherwise the desk's, whose ribbon already names the page.
func ScreenHeader(cx *core.Scope, app *state.AppState, _ func() *core.SVG, title func() string, trailing core.Node) core.Node {
	if layout := Pages.Use(cx); layout != nil {
		return layout.Header(cx, title, layout.Back(cx, app), trailing)
	}
	if app.Workbench() {
		return workbenchHeader(cx, app, title, trailing)
	}
	return deskHeader(cx, app, trailing)
}

// workbenchHeader names a page of Kaji Desktop, whose title bar has the sidebar's button and the history. Settings are named over their list (settingsColumn).
func workbenchHeader(cx *core.Scope, app *state.AppState, title func() string, trailing core.Node) core.Node {
	if core.Untracked(cx, app.ActiveNav.Get) == state.NavSettings {
		return core.Group{}
	}
	colors := ui.ColorsOf(cx)
	children := []core.Node{theme.Textf(title, 13, ui.Semibold, colors.Text)}
	if trailing != nil {
		children = append(children, trailing)
	}
	return core.View{
		TestID:    "workbench-header",
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Height: core.Pt(40), FlexShrink: core.NoShrink, Padding: core.Symmetric(0, 14), Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		Children:  children,
	}
}

// settingsColumn lists Kaji Desktop's settings at the left, in their groups, as an editor does. Kaji Studio has them as stars over the page.
func settingsColumn(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	rows := []core.Node{}
	var previous state.SettingsGroup
	for _, sec := range state.SettingsSections {
		if !app.HasSetting(sec.ID) {
			continue
		}
		v := SettingsSectionViews[sec.ID]
		if sec.Group != previous && sec.Group != "" {
			heading := theme.Textf(func() string { return settingsGroupLabel(cx, sec.Group) }, 12, ui.Semibold, colors.Muted)
			heading.Style.Margin = core.Edges{Top: 18, Bottom: 6, Left: 10}
			rows = append(rows, heading)
		} else if sec.Group != previous {
			rows = append(rows, core.View{Style: core.Style{Height: core.Pt(14)}})
		}
		previous = sec.Group
		label := func() string { return v.Label(cx) }
		selected := func() bool { return app.SettingsSection.Get() == sec.ID }
		name := theme.Textf(label, 13, ui.Regular, colors.Text)
		name.MaxLines, name.Style.FlexShrink, name.Style.MinWidth = 1, core.Shrink(1), core.Pt(0)
		rows = append(rows, motion.Button{TestID: "settings-nav-" + sec.ID, LabelFunc: label, Selected: selected, OnPress: func(core.PressEvent) { app.SettingsSection.Set(sec.ID) },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, Height: core.Pt(33), Padding: core.Symmetric(0, 8), CornerRadius: 6, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: colors.Now().Selection}
				}
				return core.Style{Hover: &core.Style{Background: ui.Alpha(colors.Text(), .06)}}
			},
			Children: []core.Node{theme.Icon(v.Icon, 15, colors.Muted), name}})
	}
	return core.View{TestID: "settings-column",
		Style: core.Style{Width: core.Pt(248), FlexShrink: core.NoShrink, MinHeight: core.Pt(0), Borders: core.Edges{Right: 1}},
		StyleFunc: func() core.Style {
			return core.Style{Background: theme.SidebarSurface(cx), BorderColors: core.EdgeColors{Right: colors.Line()}}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(48), FlexShrink: core.NoShrink, Padding: core.Symmetric(0, 8)}, Children: []core.Node{
				motion.IconButton{TestID: "btn-settings-back", Icon: lucide.ChevronLeft, Size: 28, LabelFunc: func() string { return locales.ShellBack(cx) }, OnPress: app.LeaveSettings},
				theme.Textf(func() string { return locales.NavSettings(cx) }, 15, ui.Semibold, colors.Text),
			}},
			// With several hosts the pages that set up a daemon say whose.
			core.Show{When: app.MultiHost, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.Symmetric(4, 8), FlexShrink: core.NoShrink}, Children: []core.Node{settingsHostSwitcher(cx, app)}}
			}},
			core.Scroll{TestID: "settings-column-list", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.Edges{Left: 8, Right: 8, Bottom: 16}, Gap: 1}, Children: rows},
			}},
		},
	}
}

func deskHeader(cx *core.Scope, app *state.AppState, trailing core.Node) core.Node {
	var right []core.Node
	if trailing != nil {
		right = append(right, trailing)
	}
	return core.View{
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style: core.Style{
			Direction:      core.Row,
			Wrap:           core.Wrap,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            8,
			FlexShrink:     core.NoShrink,
			Padding:        core.Symmetric(4, 14),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.NoShrink},
				Children: []core.Node{
					// Settings shows no sidebar to toggle (shell.Root), so its header goes back instead.
					core.Show{
						When: func() bool { return app.ActiveNav.Get() == state.NavSettings },
						Then: func(cx *core.Scope) core.Node {
							return motion.IconButton{
								TestID:    "btn-settings-back",
								Icon:      lucide.ChevronLeft,
								Size:      30,
								LabelFunc: func() string { return locales.ShellBack(cx) },
								OnPress:   app.LeaveSettings,
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return motion.IconButton{
								TestID:    "btn-toggle-sidebar",
								Icon:      lucide.PanelLeft,
								Size:      30,
								LabelFunc: func() string { return locales.SidebarToggle(cx) },
								OnPress:   app.ToggleTasks,
							}
						},
					},
					shellkit.HistoryButtons(cx, app),
				},
			},
			core.View{
				Style:    core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(100)},
				Children: right,
			},
		},
	}
}

func centeredEmpty(cx *core.Scope, model string, text func() string, action core.Node) core.Node {
	if core.Untracked(cx, compactMemo(cx).Get) {
		return Pages.Use(cx).Empty(cx, text, action)
	}
	colors := ui.ColorsOf(cx)
	children := []core.Node{
		motion.Miniature(model, 180, 112),
		theme.Textf(text, 14, ui.Regular, colors.Muted),
	}
	if action != nil {
		children = append(children, action)
	}
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(32),
			Gap:            10,
		},
		Children: children,
	}
}

// pointSizes offers text sizes to choose from.
func pointSizes(sizes []int) []ui.Option[int] {
	out := make([]ui.Option[int], len(sizes))
	for i, size := range sizes {
		out[i] = ui.Option[int]{Value: size, Label: strconv.Itoa(size) + " pt"}
	}
	return out
}
