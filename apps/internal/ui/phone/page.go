package phone

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/portraits"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
)

// Fill takes the room a page has.
var Fill = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), MinWidth: core.Pt(0)}

// Grow takes the room its neighbours in a row leave, however long what is in it.
var Grow = core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}

// Typing is how whatever scrolls on a phone treats the software keyboard: a tap on a button presses it and leaves the keyboard, a tap beside one puts it away, and so does pulling it down. By default the first tap would only close the keyboard, and the button would move from under the finger.
var Typing = core.ScrollBehavior{KeyboardDismissMode: core.KeyboardDismissInteractive, KeyboardShouldPersistTaps: core.KeyboardTapsHandled}

// TabPage is a tab's root page: it keeps clear of the status bar and the sides, and its list runs on under the floating tab bar, where it fades out. The list leaves TabClearance free at its end, which it reads as its bottom inset (core.Insets, core.EnvSafeArea). Column does.
func TabPage(cx *core.Scope, page func(*core.Scope) core.Node) core.Node {
	barInset(cx)
	ground := ColorsOf(cx).Background
	// Glass shows what is behind it, so nothing fades out under the system's bar.
	fades := !SystemBars(cx)
	return core.View{Style: Fill.Merge(core.Style{PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea}}), Children: []core.Node{
		inside(func(cx *core.Scope) core.Edges {
			// The bar is away while the keyboard is up.
			if kb := cx.Env().KeyboardHeight(); kb > 0 {
				return core.Edges{Bottom: kb}
			}
			return core.Edges{Bottom: TabClearance(cx)}
		}, page),
		core.Show{When: func() bool { return fades }, Then: func(cx *core.Scope) core.Node {
			return core.View{PointerEvents: core.PointerEventsNone, Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}, StyleFunc: func() core.Style {
				return core.Style{Height: core.Pt(TabClearance(cx) + 26), Gradients: []core.Gradient{core.LinearGradient(180, ground().Faded(0), ground())}}
			}}
		}},
	}}
}

// PushPage is a page pushed over the tabs. It keeps its whole content clear of the safe area and the keyboard, so nothing inside has to. A page that draws under either, as a conversation does under its composer, is mounted without it and reads core.Insets and core.EnvKeyboard itself.
func PushPage(cx *core.Scope, page func(*core.Scope) core.Node) core.Node {
	env := cx.Env()
	return core.View{Style: Fill, StyleFunc: func() core.Style {
		in := core.EnvAll(core.EnvSafeArea)
		if env.KeyboardHeight() > 0 {
			in.Bottom = core.EnvKeyboard
		}
		return core.Style{PaddingEnv: in}
	}, Children: []core.Node{inside(func(*core.Scope) core.Edges { return core.Edges{} }, page)}}
}

// inside builds page in a place that has insets of its own.
func inside(insets func(*core.Scope) core.Edges, page func(*core.Scope) core.Node) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		core.ProvideInsets(cx, func() core.Edges { return insets(cx) })
		return page(cx)
	})
}

// ListPage is a pushed page that ends in a list: the list runs on under the home indicator and ends clear of it by its bottom inset, which Column reads. A page with something at its foot is a PushPage.
func ListPage(cx *core.Scope, page func(*core.Scope) core.Node) core.Node {
	barInset(cx)
	env := cx.Env()
	typing := func() bool { return env.KeyboardHeight() > 0 }
	return core.View{Style: Fill, StyleFunc: func() core.Style {
		in := core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea, Right: core.EnvSafeArea}
		if typing() {
			in.Bottom = core.EnvKeyboard
		}
		return core.Style{PaddingEnv: in}
	}, Children: []core.Node{inside(func(*core.Scope) core.Edges {
		if typing() {
			return core.Edges{}
		}
		return core.Edges{Bottom: env.SafeArea().Bottom}
	}, page)}}
}

// TabHeader is the header of a tab's root page: its title, the number of computers online, the page's own actions and the user's portrait, which opens Settings. The title stays whole, and very large text gets smaller. Beside a page the column is too narrow for both, as is the narrowest phone for a long title, and the number stands under them. The bar that says the computer is offline stands under it.
func TabHeader(cx *core.Scope, app *state.AppState, title func() string, actions ...core.Node) core.Node {
	// room is what the title and the actions leave for the computer. It does not depend on what stands in it.
	room := core.NewSignal(cx, hostWordsRoom)
	name := core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, AdjustsFontSizeToFit: true, MinimumFontScale: .5, Style: TypeTitle.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), StyleFunc: theme.Colored(ColorsOf(cx).Text)}
	measure := func(b core.Bounds) { room.Set(b.Size.Width) }
	columns := navigation.Of(app.Shell).PhoneColumns.Get
	below := func() bool { return columns() || cx.Env().Window().Width < narrowPhone }
	about := []core.Node{name, core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, FlexGrow: 1, FlexBasis: core.Pt(0)}, StyleFunc: func() core.Style {
		if below() {
			return core.Style{MinWidth: core.Pt(0)}
		}
		return core.Style{MinWidth: core.Pt(Target)}
	}, OnLayout: measure, Children: []core.Node{
		core.Show{When: func() bool { return !below() }, Then: func(cx *core.Scope) core.Node { return hostScope(cx, app, room.Get, false) }},
	}}}
	keys := append(slices.Clip(actions), base.Button{TestID: "open-settings", LabelFunc: func() string { return locales.NavSettings(cx) }, OnPress: func(core.PressEvent) { navigation.Of(app.Shell).OpenSettings() },
		Style: core.Style{Width: core.Pt(Target), Height: core.Pt(Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: Pressed(cx),
		Children: []core.Node{FaceAvatar{Size: AvatarOwner, Face: func() string { return portraits.Owner }}}})
	under := core.Show{When: below, Then: func(cx *core.Scope) core.Node {
		// The target is higher than the line, so it reaches into the title's row and the margin of the list below.
		return core.View{Style: core.Style{Direction: core.Row, Margin: core.Edges{Top: -8, Bottom: -2}, Padding: core.Edges{Left: Inset, Right: Inset}}, Children: []core.Node{hostScope(cx, app, func() core.Points { return hostWordsRoom }, true)}}
	}}
	if bar := systemBarKey.Use(cx); bar != nil {
		bar.put(cx, &barContent{name: title,
			middle: core.View{Style: Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter}), Children: about},
			right:  core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: keys},
		})
		return core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{under, OfflineBar(cx, app), demoBar(cx, app)}}
	}
	return core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(56), Padding: core.Edges{Left: Inset, Right: 8}}, StyleFunc: func() core.Style {
			if columns() {
				return core.Style{MinHeight: core.Pt(52)}
			}
			return core.Style{}
		}, Children: append(about, Glass(cx, keys...))},
		under,
		OfflineBar(cx, app),
		demoBar(cx, app),
	}}
}

// Barred reports whether TabHeader has a bar under it, OfflineBar or the demo's (tracked).
func Barred(app *state.AppState) func() bool {
	return func() bool { return offline(app, app.PhoneCopy.ListAt) || app.InDemo() }
}

// demoBar says that what the page shows is the demo, and ends it.
func demoBar(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: app.InDemo, Then: func(cx *core.Scope) core.Node {
		colors := ColorsOf(cx)
		return core.View{TestID: "demo-bar", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11, MinHeight: core.Pt(52), Margin: core.Edges{Left: DeckInset, Right: DeckInset, Bottom: 4}, Padding: core.Edges{Left: 14, Right: 6}, FlexShrink: core.NoShrink}.Merge(Rounded(RadiusCard)), StyleFunc: theme.Filled(colors.Surface2), Children: []core.Node{
			theme.Icon(lucide.FlaskConical, 19, colors.Muted),
			Label(func() string { return locales.PhoneDemo(cx) }, TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
			TextAction(cx, "demo-leave", func() string { return locales.PhoneDemoLeave(cx) }, app.LeaveDemo),
		}}
	}}
}

// Notifying is whether this device tells the user that a session waits.
type Notifying struct {
	// Known is false until the system has answered for the first time.
	Known      bool
	Permission core.NotificationPermission
	// Paused says that the user has turned the app's notifications off.
	Paused bool
}

// Silent reports whether the device tells nothing although it could.
func (n Notifying) Silent() bool {
	return n.Known && n.Permission != core.NotificationsUnavailable && (n.Paused || n.Permission != core.NotificationsGranted)
}

// WatchNotifying follows whether this device tells the user, for as long as cx lives, and returns with it what asks for the permission while the system has not asked yet. The system does not say when the permission changes, so it is read again when the app comes back to the foreground, where the user may have come from its settings, and when a page comes or goes, which may have asked for it.
func WatchNotifying(cx *core.Scope, app *state.AppState) (notifying func() Notifying, ask func()) {
	known, permission := core.NewSignal(cx, false), core.NewSignal(cx, core.NotificationsUnavailable)
	answer := func(p core.NotificationPermission) {
		cx.Batch(func() {
			permission.Set(p)
			known.Set(true)
		})
	}
	cx.Effect(func() {
		navigation.Of(app.Shell).PhoneTop()
		if cx.Env().Lifecycle() != core.LifecycleBackground {
			cx.Untrack(func() { cx.NotificationPermission(answer) })
		}
	})
	return func() Notifying {
			return Notifying{Known: known.Get(), Permission: permission.Get(), Paused: !app.NotificationPreferences().Enabled}
		}, func() {
			if permission.GetUntracked() == core.NotificationsNotAsked {
				cx.RequestNotificationPermission(answer)
			}
		}
}

// HostName is the name of the computer the app shows.
func HostName(app *state.AppState) string {
	id := app.ActiveHostID.Get()
	hosts := app.Hosts.Get()
	for i := range hosts {
		h := &hosts[i]
		if h.ID == id {
			return cmp.Or(state.ReadableHostName(h.Name, h.URL), id)
		}
	}
	if h := app.DialedHost(); h.ID == id {
		return cmp.Or(state.ReadableHostName(h.Name, h.URL), id)
	}
	return id
}

// hostWordsRoom is the least room in which the number of computers stands with its word. The digits alone fit beside the dot everywhere.
const hostWordsRoom core.Points = 80

// narrowPhone is the width below which a tab's title of seven Japanese characters does not fit beside the page's actions and the number of computers.
const narrowPhone core.Points = 360

// hostScope says how many computers of the fleet are online, with a dot that goes out while the app reaches none, and opens the list of them. Any of them leads to all, so which one the app is connected to is not for the user to know here. Where room is short the number stands alone. under is the line under the title, which gives it more room.
func hostScope(cx *core.Scope, app *state.AppState, room func() core.Points, under bool) core.Node {
	colors := ColorsOf(cx)
	face := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(Target), Padding: core.Symmetric(0, 6), FlexShrink: core.Shrink(1), MinWidth: core.Pt(Target)}
	label := core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pt(120)}
	if under {
		face.Padding, face.MaxWidth = core.Edges{Right: 6}, core.Pct(100)
		label = core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	}
	online := func() bool { return app.ShownStatus() == "connected" }
	words := func() string {
		switch {
		case online():
			return locales.PhComputersOnline(cx, strconv.Itoa(app.OnlineComputers()))
		case app.ShownStatus() == "connecting":
			return locales.PhSettingsConnecting(cx)
		}
		return locales.HomeHostOffline(cx)
	}
	named := core.NewMemo(cx, func() bool { return room() >= hostWordsRoom }).Get
	return base.Button{TestID: "home-host", LabelFunc: func() string { return locales.SettingsHosts(cx) + ", " + words() },
		OnPress: func(core.PressEvent) { navigation.Of(app.Shell).SelectMobileTab(navigation.MobileTabHosts) },
		Style:   face, StyleFunc: Pressed(cx), Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				if online() {
					return core.Style{Background: colors.Up()}
				}
				return core.Style{Background: colors.Faint()}
			}},
			core.Show{When: named, Then: func(*core.Scope) core.Node {
				return Label(words, TypeScope.Merge(label), colors.Muted, 1)
			}, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: online, Then: func(*core.Scope) core.Node {
					return core.Text{TestID: "home-host-online", ContentFunc: func() string { return strconv.Itoa(app.OnlineComputers()) }, NoFontScaling: true, MaxLines: 1, Style: TypeScope.Merge(core.Style{FlexShrink: core.NoShrink}), StyleFunc: theme.Colored(colors.Muted)}
				}}
			}},
		}}
}

// PushHeader is the header of a pushed page: back, what the page is about and what can be done with it.
type PushHeader struct {
	// Title is nil on a page that names itself under the header.
	Title func() string
	// Detail is a faint second line, and Avatar stands before both. With OnTitle they are one target.
	Detail  func() string
	Avatar  core.Node
	OnTitle func()
	// TitleID is the target's test id, and Scoped draws it as a choice of what the page shows, a chevron down at Detail.
	TitleID string
	Scoped  bool
	// Waiting is how many other conversations wait for the user, an orange count beside back.
	Waiting func() int
	// Lined draws a hairline below, over a thread that scrolls.
	Lined    bool
	Trailing core.Node
	// Back leaves the page. A level the page has open (InPage) closes first. Nil is a page with nothing to go back to, and no key for it.
	Back func()
}

func (h PushHeader) Render(cx *core.Scope) core.Node {
	colors, levels := ColorsOf(cx), levelsKey.Use(cx)
	waiting := func() int {
		if h.Waiting == nil {
			return 0
		}
		return h.Waiting()
	}
	// leading is the key before the title, with the number of conversations that wait where the user does not see them.
	leading := func(id string, icon Icon, size core.Points, label func() string, waiting func() int, press func()) core.Node {
		return base.Button{TestID: id, LabelFunc: func() string {
			if n := waiting(); n > 0 {
				return label() + ", " + locales.PhoneWaitingElsewhere(cx, n)
			}
			return label()
		}, OnPress: func(core.PressEvent) { press() }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, MinWidth: core.Pt(Target), Height: core.Pt(Target), FlexShrink: core.NoShrink}, StyleFunc: Pressed(cx), Children: []core.Node{
			theme.Icon(icon, size, colors.Text),
			core.Show{When: func() bool { return waiting() > 0 }, Then: func(*core.Scope) core.Node {
				return core.View{TestID: "back-waiting", Style: core.Style{MinWidth: core.Pt(22), Height: core.Pt(22), CornerRadius: 11, Padding: core.Symmetric(0, 6), Margin: core.Edges{Right: 6}, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(colors.WaitingFill), Children: []core.Node{
					core.Text{ContentFunc: func() string { return strconv.Itoa(waiting()) }, NoFontScaling: true, Style: TypeMeta.Merge(core.Style{FontWeight: ui.Bold}), StyleFunc: theme.Colored(func() core.Color { return core.RGB(0x1A0C04) })},
				}}
			}},
		}}
	}
	back := core.Node(leading("btn-mobile-back", lucide.ChevronLeft, 27, func() string { return locales.ShellBack(cx) }, waiting, func() {
		if levels == nil || !levels.Back(cx) {
			h.Back()
		}
	}))
	if h.Back == nil {
		back = nil
	}
	one := core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	// marked puts the chevron of the target after the line it belongs to.
	marked := func(line core.Node, icon Icon) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: []core.Node{line, theme.Icon(icon, 15, colors.Faint)}}
	}
	var lines []core.Node
	if h.Title != nil {
		title := core.Node(core.Text{Role: core.RoleHeader, ContentFunc: h.Title, MaxLines: 1, Style: TypeNavTitle.Merge(one), StyleFunc: theme.Colored(colors.Text)})
		if h.OnTitle != nil && !h.Scoped {
			title = marked(title, lucide.ChevronRight)
		}
		lines = append(lines, title)
	}
	if h.Detail != nil {
		lines = append(lines, core.Show{When: func() bool { return h.Detail() != "" }, Then: func(*core.Scope) core.Node {
			detail := core.Node(Label(h.Detail, TypeMeta.Merge(core.Style{LineHeight: 17}).Merge(one), colors.Faint, 1))
			if h.Scoped {
				detail = marked(detail, lucide.ChevronDown)
			}
			return detail
		}})
	}
	middle := []core.Node{core.View{Style: Grow, Children: lines}}
	if h.Avatar != nil {
		middle = append([]core.Node{h.Avatar}, middle...)
	}
	title := core.Node(core.View{Style: Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}), Children: middle})
	if h.OnTitle != nil {
		label := h.Title
		if h.Scoped {
			label = func() string { return h.Title() + ", " + h.Detail() }
		}
		title = base.Button{TestID: h.TitleID, LabelFunc: label, OnPress: func(core.PressEvent) { h.OnTitle() }, Style: Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(Target)}), StyleFunc: Pressed(cx), Children: middle}
	}
	if at := besideKey.Use(cx); at != nil {
		hidden := at.stack.ListHidden.Get
		list := leading("phone-list-toggle", lucide.PanelLeft, 21, func() string {
			if hidden() {
				return locales.PhoneListShow(cx)
			}
			return locales.PhoneListHide(cx)
		}, func() int {
			if !hidden() {
				return 0
			}
			return waiting()
		}, func() { at.stack.ToggleList() })
		own := back
		back = core.Show{When: func() bool { return !at.first() || levels != nil && levels.Open() }, Then: func(*core.Scope) core.Node { return own }, Else: func(*core.Scope) core.Node { return list }}
	}
	if bar := systemBarKey.Use(cx); bar != nil {
		bar.put(cx, &barContent{name: h.Title, left: back, middle: title, right: h.Trailing})
		return nil
	}
	kids, left := []core.Node{title}, Inset
	if back != nil {
		kids, left = []core.Node{Glass(cx, back), title}, 8
	}
	if h.Trailing != nil {
		kids = append(kids, Glass(cx, h.Trailing))
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(56), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		buttons, line := windowButtons(cx), colors.Background()
		if h.Lined {
			line = colors.Line()
		}
		return core.Style{Padding: core.Edges{Left: left + buttons.Left, Right: 8 + buttons.Right}, BorderColors: core.EdgeColors{Bottom: line}}
	}, Children: kids}
}

// PageHeader is a PushHeader with a title and at most one action.
func PageHeader(cx *core.Scope, title func() string, back func(), trailing core.Node) core.Node {
	return PushHeader{Title: title, Back: back, Trailing: trailing}
}

// Column scrolls a page's list, at most MaxWidth wide in the middle of a wider screen, with its last row clear of what lies over the page's end.
func Column(id string, children ...core.Node) core.Scroll {
	return core.Scroll{Behavior: Typing, TestID: id, Style: Fill, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(MaxWidth), AlignSelf: core.AlignCenter, Padding: core.Edges{Bottom: 12}, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}}, Children: children},
	}}
}

// Online reports whether the host answers (tracked, also for each new connection). Everything that sends is disabled while it does not.
func Online(app *state.AppState) bool { return app.Connected() }

// OfflineBar says that the host does not answer and since when, and dials it again. It leaves the app the time to get a lost connection back by itself. What the page showed last stays readable under it.
func OfflineBar(cx *core.Scope, app *state.AppState) core.Node {
	return OfflineBarOf(cx, app, app.PhoneCopy.ListAt)
}

// offline reports whether OfflineBarOf shows (tracked).
func offline(app *state.AppState, at func() time.Time) bool {
	return !app.Regaining() && (!Online(app) || !at().IsZero())
}

// OfflineBarOf is OfflineBar of a page whose content the phone kept at the time that at returns, zero for what the host sent since the app started. It stays until the host has sent that content anew.
func OfflineBarOf(cx *core.Scope, app *state.AppState, at func() time.Time) core.Node {
	colors := ColorsOf(cx)
	dialing := func() bool { return app.ConnStatus.Get() == "connecting" || Online(app) }
	return core.Show{When: func() bool { return offline(app, at) }, Then: func(cx *core.Scope) core.Node {
		now := usageview.MinuteClock(cx)
		return core.View{TestID: "phone-offline", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11, MinHeight: core.Pt(52), Margin: core.Edges{Left: DeckInset, Right: DeckInset, Bottom: 4}, Padding: core.Edges{Left: 14, Right: 6}, FlexShrink: core.NoShrink}.Merge(Rounded(RadiusCard)), StyleFunc: theme.Filled(colors.Surface2), Children: []core.Node{
			theme.Icon(lucide.WifiOff, 19, colors.Muted),
			Label(func() string {
				now.Get()
				kept := at()
				switch lost := app.LostAt.Get(); {
				case !kept.IsZero() && !app.ActiveHostNeedsPairing():
					return locales.EditorOfflineCopy(cx, workspace.OfflineCopyTime(cx, kept, cx.WallTime()))
				case app.ConnStatus.Get() == "connecting":
					return locales.PhSettingsConnecting(cx)
				case app.ActiveHostNeedsPairing():
					return locales.PhonePairNeeded(cx, HostName(app))
				// Other computers still answer, so the bar says which one does not.
				case lost.IsZero() || slices.ContainsFunc(app.RemoteHosts(), func(h state.RemoteHost) bool { return h.Status == state.RemoteOnline }):
					return locales.PhoneOffline(cx, HostName(app))
				default:
					return lostFor(cx, now.Get().Sub(lost))
				}
			}, TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
			core.Show{When: dialing, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.Symmetric(0, 13)}, Children: []core.Node{ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted}}}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: app.ActiveHostNeedsPairing, Then: func(cx *core.Scope) core.Node {
					return TextAction(cx, "phone-pair-again", func() string { return locales.PhonePairAgain(cx) }, app.OpenAddHost)
				}, Else: func(cx *core.Scope) core.Node { return reconnect(cx, app) }}
			}},
		}}
	}}
}

// lostFor says how long ago the host stopped answering.
func lostFor(cx *core.Scope, d time.Duration) string {
	switch {
	case d < time.Minute:
		return locales.PhoneLostNow(cx)
	case d < time.Hour:
		return locales.PhoneLostMinutes(cx, int(d.Minutes()))
	case d < 48*time.Hour:
		return locales.PhoneLostHours(cx, int(d.Hours()))
	}
	return locales.PhoneLostDays(cx, int(d.Hours()/24))
}

// reconnect dials the current host again.
func reconnect(cx *core.Scope, app *state.AppState) core.Node {
	return TextAction(cx, "phone-reconnect", func() string { return locales.PhoneReconnect(cx) }, app.Reconnect)
}

// Unreached stands in for a page's content when there is none because its computer does not answer, with what brings it back when waiting is not enough. It stays empty until the first attempt has failed, which an ordinary start never sees.
func Unreached(cx *core.Scope, app *state.AppState) core.Node {
	failed := core.NewSignal(cx, false)
	cx.Effect(func() {
		if status := app.ShownStatus(); status != "connecting" {
			failed.Set(status != "connected")
		}
	})
	return core.Show{When: failed.Get, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "phone-unreached", Children: []core.Node{EmptyList(cx, lucide.MonitorOff, func() string {
			if help := app.ConnHelp.Get(); help != "" {
				return help
			}
			return locales.PhoneUnreached(cx, HostName(app))
		})}}
	}}
}
