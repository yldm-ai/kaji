// Package mobile is the phone's app: its own root and navigation, and the screens to see, approve, dispatch and be notified from a phone. It stands on what it shares with the desktop's shell, the state package, the presentation in hostview and what every root does in approot. Only the executable in apps/companion imports it, so none of it is in the desktop's.
package mobile

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	mobilepages "github.com/yldm-ai/kaji/apps/companion/internal/mobile/pages"
	spaceui "github.com/yldm-ai/kaji/apps/companion/internal/mobile/spaces"
	threadui "github.com/yldm-ai/kaji/apps/companion/internal/mobile/thread"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	orderui "github.com/yldm-ai/kaji/apps/companion/internal/phone/orders"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/locales"
)

// Shell is the compact layout of the active host: four root tabs, the pages pushed over them (navigation.PhoneRoute) and what opens over any page. It never mounts the 3D world, whatever the size or orientation. Every page keeps clear of the safe area and the keyboard itself (phone.TabPage, phone.PushPage).
func Shell(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.ActiveHostID.Get() == "" }, Then: func(cx *core.Scope) core.Node { return mobilepages.PhoneNoHost(cx, app) }, Else: func(cx *core.Scope) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			app.ActiveHostID.Get()
			return core.Untracked(cx, func() core.Node { return hostShell(cx, app) })
		})
	}}
}

func hostShell(cx *core.Scope, app *state.AppState) core.Node {
	sh, colors := navigation.Of(app.Shell), phone.ColorsOf(cx)
	columns := core.NewMemo(cx, func() bool { return twoColumns(cx.Env()) }).Get
	sh.PhoneColumns.Set(core.Untracked(cx, columns))
	cx.Effect(func() { sh.PhoneColumns.Set(columns()) })
	offsets := map[string]core.Point{}
	company := mobilepages.NewPhoneStudio(cx, app)
	// The zero route is the root.
	routes := func() []navigation.PhoneRoute {
		return append([]navigation.PhoneRoute{{}}, sh.PhoneRoutes()...)
	}
	nav := base.NewNav(cx, core.Untracked(cx, routes)...)
	cx.Effect(func() {
		to := routes()
		cx.Untrack(func() { nav.SetRoutesKeeping(navigation.PhoneRoute.Same, to...) })
	})

	// Back closes what the tab has open in its own place, then goes from another tab to Control, where it is the system's. The pages over a tab are the stack's to pop.
	levels := map[navigation.MobileTab]*phone.Levels{}
	open := func() bool {
		l := levels[sh.MobileTab()]
		return l != nil && l.Open()
	}
	cx.OnBackPressWith(func() bool {
		if l := levels[core.Untracked(cx, sh.MobileTab)]; l != nil && l.Back(cx) {
			return true
		}
		return sh.MobileBack()
	}, core.BackOptions{Takes: func() bool {
		return core.Untracked(cx, func() bool {
			return len(sh.PhoneRoutes()) == 0 && (open() || sh.MobileBackTakes())
		})
	}})

	mobilepages.NameComputers(cx, app)
	tab := func(id navigation.MobileTab, content func(*core.Scope) core.Node) core.Node {
		// A page keeps its scroll and input state while another tab shows.
		active, seen := func() bool { return sh.MobileTab() == id }, false
		return core.View{Style: phone.Fill, StyleFunc: func() core.Style {
			if !active() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: []core.Node{core.Show{When: func() bool { seen = seen || active(); return seen }, Then: func(cx *core.Scope) core.Node {
			levels[id] = phone.ProvideLevels(cx, false)
			phone.ProvideShown(cx, active)
			return content(cx)
		}}}}
	}
	root := func(cx *core.Scope) core.Node {
		phone.ProvideOffsets(cx, offsets)
		return core.View{TestID: "tabbar", Style: phone.Fill, Children: []core.Node{
			tab(navigation.MobileTabControl, func(cx *core.Scope) core.Node { return mobilepages.PhoneControl(cx, app, company) }),
			tab(navigation.MobileTabSpaces, func(cx *core.Scope) core.Node { return spaceui.PhoneSpaces(cx, app) }),
			tab(navigation.MobileTabHosts, func(cx *core.Scope) core.Node { return hostsTab(cx, app) }),
			tab(navigation.MobileTabTeam, func(cx *core.Scope) core.Node { return mobilepages.PhoneTeam(cx, app, company) }),
			core.Show{When: func() bool { return cx.Env().KeyboardHeight() == 0 }, Then: func(cx *core.Scope) core.Node { return tabBar(cx, app) }},
		}}
	}
	pages := nav.Stack(phone.Fill, func(cx *core.Scope, r navigation.PhoneRoute, _ func() int) base.NavPage {
		p := base.NavPage{HeaderHidden: true, Style: phone.Fill, StyleFunc: theme.Filled(colors.Background)}
		if r.Page == "" {
			phone.UseSystemBar(cx, &p)
			// The tabs are under the pages, or beside them. Going from one to the other builds the tabs anew and leaves every page as it is, with its draft and its place.
			p.Children = []core.Node{core.Show{When: columns, Then: noPage, Else: root}}
			return p
		}
		phone.UseSystemBar(cx, &p)
		l := phone.ProvideLevels(cx, true)
		phone.ProvideFirst(cx, sh, core.NewMemo(cx, func() bool {
			over := sh.PhoneRoutes()
			return columns() && len(over) > 0 && over[0].Same(r)
		}).Get)
		// A page of one of the computer's sections shows a detail in its list's place, which goes first too.
		held := func() bool { return l.Open() || r.Page == navigation.PhoneSection && sh.PhonePartOpen() }
		p.NoPopOnBackFunc, p.NoPopOnSwipeFunc = held, held
		// The stack asks NoPopOnBackFunc after this has run, so the level closes once the press is over: https://github.com/nsgo-dev/nsgo/issues/5478
		p.OnBackPress = func() {
			if core.Untracked(cx, held) {
				cx.Post(func() {
					if !l.Back(cx) {
						sh.MobileBack()
					}
				})
			}
		}
		p.OnDismiss = func() { sh.PhonePopped(r) }
		p.Children = []core.Node{page(cx, app, company, r)}
		return p
	})
	// Named by the computer, so that another one's pages start at their top and with nothing focused.
	return core.View{TestID: "phone-host-" + core.Untracked(cx, app.ActiveHostID.Get), Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
		core.View{Style: phone.Fill.Merge(core.Style{Direction: core.Row}), Children: []core.Node{
			core.Show{When: columns, Then: func(cx *core.Scope) core.Node {
				window := func() core.Points { return cx.Env().Window().Width }
				wanted := core.NewSignal(cx, core.Points(sh.ListWidth.GetUntracked()))
				width := func() core.Points { return tabsWidth(window(), wanted.Get()) }
				return core.Group{
					// Put away, the tabs keep their place and what is typed in them.
					core.View{TestID: "phone-tabs-column", Style: core.Style{FlexShrink: core.NoShrink, Borders: core.Edges{Right: 1}}, StyleFunc: func() core.Style {
						if !sh.TabsShown() {
							return core.Style{Display: core.DisplayNone}
						}
						return core.Style{Width: core.Pt(width()), BorderColors: core.EdgeColors{Right: colors.Line()}}
					}, Children: []core.Node{root(cx)}},
					core.Show{When: sh.TabsShown, Then: func(cx *core.Scope) core.Node {
						return tabsHandle(cx, window, width, wanted.Set, func() { _ = sh.ListWidth.Set(float64(wanted.GetUntracked())) })
					}},
				}
			}},
			pages,
		}},
		mobilepages.PhoneCompose(cx, app, company), mobilepages.PhoneCall(cx, app),
	}}
}

// The window from which the tabs stand beside the pages they push: an unfolded phone or a tablet, whichever way it is held. A phone on its side is as wide, and too low for a list and a keyboard.
const (
	columnsWidth  core.Points = 670
	columnsHeight core.Points = 540
)

func twoColumns(env *core.Env) bool {
	w, idiom := env.Window(), env.Idiom()
	return (idiom == core.IdiomPhone || idiom == core.IdiomTablet) && w.Width >= columnsWidth && w.Height >= columnsHeight
}

// How narrow and how wide the tabs can be made, and what they always leave for the page beside them.
const (
	tabsNarrowest core.Points = 280
	tabsWidest    core.Points = 480
	pageNarrowest core.Points = 340
)

// tabsWidth is how much of a window the tabs take beside a page: what the user wants as far as both stay usable, and at 0 what a phone gives them, less than half.
func tabsWidth(window, wanted core.Points) core.Points {
	if wanted <= 0 {
		return min(max(window*.38, 320), 390)
	}
	return max(tabsNarrowest, min(wanted, tabsWidest, window-pageNarrowest))
}

// tabsHandle stands on the line between the tabs and the page and makes the tabs wider or narrower. A double tap gives them their own width again.
func tabsHandle(cx *core.Scope, window, width func() core.Points, set func(core.Points), keep func()) core.Node {
	colors := phone.ColorsOf(cx)
	var start core.Points
	moved := false
	// The width follows the finger from what shows, also when the window holds back what was wanted. A tap is a drag that stays where it began and changes nothing.
	move := func(offset core.Points) {
		if moved = moved || offset != 0; moved {
			set(tabsWidth(core.Untracked(cx, window), max(1, start+offset)))
		}
	}
	return base.ResizeHandle{
		TestID: "phone-tabs-resize", Axis: base.Horizontal, Thickness: 12, LabelFunc: func() string { return locales.PhoneListResize(cx) },
		OnDragStart: func() { start, moved = core.Untracked(cx, width), false }, OnDragMove: move,
		OnDragEnd:     func(offset core.Points) { move(offset); keep() },
		OnDoublePress: func() { set(0); keep() },
		Value: func() core.AccessibilityValue {
			return core.AccessibilityValue{Min: float32(tabsNarrowest), Max: float32(min(tabsWidest, window()-pageNarrowest)), Now: float32(width())}
		},
		ThumbStyle: core.Style{Width: core.Pt(4), Height: core.Pt(36), CornerRadius: 2},
		ThumbStyleOf: func(s base.ResizeHandleState) core.Style {
			if s == base.HandleIdle {
				return core.Style{Background: colors.Faint()}
			}
			return core.Style{Background: colors.Text()}
		},
	}
}

// noPage stands beside the tabs until a page is opened.
func noPage(cx *core.Scope) core.Node {
	return core.View{TestID: "phone-no-page", Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{theme.Icon(lucide.MessagesSquare, 40, phone.ColorsOf(cx).Faint)}}
}

// page is the page of route r. Each brings its header and its insets.
func page(cx *core.Scope, app *state.AppState, company *orderui.PhoneStudio, r navigation.PhoneRoute) core.Node {
	switch r.Page {
	case navigation.PhoneThread:
		return threadui.PhoneView(cx, app)
	case navigation.PhonePane:
		return threadui.PhonePane(cx, app, state.PaneKind(r.ID))
	case navigation.PhoneThreadDetail:
		return threadui.PhoneThreadDetail(cx, app, r.ID)
	case navigation.PhoneContact:
		return mobilepages.PhoneContact(cx, app, company, r.ID)
	case navigation.PhoneOrders:
		return mobilepages.PhoneOrders(cx, app, company)
	case navigation.PhoneOrder:
		return mobilepages.PhoneOrder(cx, app, company, r.ID)
	case navigation.PhoneBot:
		return mobilepages.PhoneBot(cx, app, r.ID)
	case navigation.PhoneGroup:
		return mobilepages.PhoneGroup(cx, app, r.ID)
	case navigation.PhoneTeamDetail:
		return mobilepages.PhoneTeamDetail(cx, app, company, r.ID)
	case navigation.PhoneSettings:
		return mobilepages.PhoneSettings(cx, app)
	case navigation.PhoneSettingsPage:
		return mobilepages.PhoneSettingsPage(cx, app, r.ID)
	case navigation.PhoneSection:
		return mobilepages.PhoneSection(cx, app, state.NavSection(r.ID))
	case navigation.PhoneHost:
		return hostPage(cx, app, r.ID)
	case navigation.PhoneNotifications:
		return notificationsPage(cx, app)
	case navigation.PhoneSessions:
		return mobilepages.PhoneSessions(cx, app, r.ID)
	case navigation.PhoneSettingsDetail:
		return mobilepages.PhoneSettingsDetail(cx, app, r.ID)
	}
	return mobilepages.PhoneUsage(cx, app)
}

// tabBar is the root pages and the compose key.
func tabBar(cx *core.Scope, app *state.AppState) core.Node {
	sh := navigation.Of(app.Shell)
	tab := func(id string, icon phone.Icon, text func(*core.Scope) string, of navigation.MobileTab) phone.Tab {
		return phone.Tab{TestID: id, Icon: icon, Text: func() string { return text(cx) }, Selected: func() bool { return sh.MobileTab() == of }, OnPress: func() { sh.SelectMobileTab(of) }}
	}
	control := tab("tab-control", lucide.Activity, locales.TabControl, navigation.MobileTabControl)
	control.Waits = app.Control.Waiting
	hosts := tab("tab-hosts", lucide.Server, locales.SettingsHosts, navigation.MobileTabHosts)
	hosts.Waits = func() int {
		if app.Resources.Notice() != nil {
			return 1
		}
		return 0
	}
	return phone.TabBar(cx,
		phone.IconButton{TestID: "compose-key", Label: func() string { return locales.PhoneNewConversation(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { sh.OpenCompose(navigation.ComposeTarget{}) }},
		tab("tab-team", lucide.UsersRound, locales.PhoneTeam, navigation.MobileTabTeam),
		control,
		tab("tab-spaces", lucide.FolderOpen, locales.NavSpaces, navigation.MobileTabSpaces),
		hosts,
	)
}
