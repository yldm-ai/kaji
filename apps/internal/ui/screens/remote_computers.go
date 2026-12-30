package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// remoteComputerTitle names the computer whose screen shows. With several of them it is the menu to go to another one.
func remoteComputerTitle(cx *core.Scope, app *state.AppState) core.Node {
	computers := app.RemoteDesktop.Computers
	name := func(cx *core.Scope, more bool) core.Node {
		title := core.Text{MaxLines: 1, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 15, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(func() core.Color { return remoteTheme(cx).Text })}
		title.ContentFunc = func() string {
			if computers.Choosing.Get() {
				if app.RemoteDesktop.SimulatorsPage.Get() {
					return locales.RemoteDesktopSimulators(cx)
				}
				return locales.NavRemoteDesktop(cx)
			}
			// Beside the menus of a phone there is room for little more than the name.
			if more {
				return app.ActiveHostName()
			}
			return locales.CampusMessage(cx) + "  ·  " + app.ActiveHostName()
		}
		row := core.View{TestID: "relay-channel", Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{motion.Portrait("luna", 30), title}}
		if more {
			row.Children = append(row.Children, theme.Icon(lucide.ChevronDown, 15, func() core.Color { return remoteTheme(cx).Dim }))
		}
		return row
	}
	return core.Show{
		When: func() bool { return !computers.Choosing.Get() && len(app.Computers()) > 1 },
		Then: func(cx *core.Scope) core.Node {
			cx.Cleanup(computers.StopWatching)
			return motion.Menu{
				TestID:    "remote-desktop-computers",
				LabelFunc: func() string { return app.ActiveHostName() + ", " + locales.RemoteComputersChoose(cx) },
				MaxHeight: 420,
				Face:      name(cx, true),
				OnOpenChange: func(is bool, _ base.Reason) {
					if is {
						computers.Watch()
					} else {
						computers.StopWatching()
					}
				},
				Children: []core.Node{
					core.Each(remoteConnectable(cx, app), func(c state.RemoteComputer) string { return c.Key }, func(cx *core.Scope, c func() state.RemoteComputer, _ func() int) core.Node {
						return motion.MenuItem{
							TestID:   "remote-computer-" + core.Untracked(cx, c).Key,
							TextFunc: func() string { return remoteComputerName(cx, app, c().Host) },
							Checked:  func() bool { return c().Current },
							OnSelect: func() { computers.Choose(core.Untracked(cx, c).Host) },
							Trailing: core.Text{
								ContentFunc: func() string { return remoteComputerWords(cx, c()) },
								MaxLines:    1, Style: ui.TypeCaption.Merge(core.Style{Margin: core.Edges{Left: 16}, FlexShrink: core.Shrink(1)}), StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted),
							},
						}
					}),
					remoteComputersRest(cx, app, ui.ColorsOf(cx).Muted),
				},
			}
		},
		Else: func(cx *core.Scope) core.Node { return name(cx, false) },
	}
}

// remoteComputers is the page of the computers to choose from, in place of a screen.
func remoteComputers(cx *core.Scope, app *state.AppState) core.Node {
	computers := app.RemoteDesktop.Computers
	computers.Watch()
	cx.Cleanup(computers.StopWatching)
	list := remoteConnectable(cx, app)
	return core.Scroll{
		TestID: "remote-computers",
		Style:  core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
		Children: []core.Node{core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 8, Bottom: 24}}, Children: []core.Node{
			core.Each(list, func(c state.RemoteComputer) string { return c.Key }, func(cx *core.Scope, c func() state.RemoteComputer, _ func() int) core.Node {
				return remoteComputerRow(cx, app, c, func() { computers.Choose(core.Untracked(cx, c).Host) })
			}),
			core.Show{When: func() bool { return len(list()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{
					theme.Textf(func() string { return locales.RemoteComputersNone(cx) }, 14, ui.Regular, func() core.Color { return remoteTheme(cx).Text }),
				}}
			}},
			remoteComputersRest(cx, app, func() core.Color { return remoteTheme(cx).Dim }),
		}}},
	}
}

func remoteComputerRow(cx *core.Scope, app *state.AppState, c func() state.RemoteComputer, press func()) core.Node {
	name := func() string { return hostview.Name(cx, c().Host) }
	words := func() string {
		if address := hostview.Address(app, c().Host); address != "" {
			return address + " · " + remoteComputerWords(cx, c())
		}
		return remoteComputerWords(cx, c())
	}
	return core.View{
		TestID:    "remote-computer-" + core.Untracked(cx, c).Key,
		Role:      core.RoleButton,
		LabelFunc: func() string { return name() + ", " + words() },
		OnPress:   func(core.PressEvent) { press() },
		Style:     core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}},
		StyleFunc: func() core.Style {
			c := remoteTheme(cx)
			return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(64), Padding: core.Symmetric(10, 16), CornerRadius: 16,
				Background: c.Surface, BorderWidth: 1, BorderColor: c.Hairline, Hover: &core.Style{Background: c.SurfaceHover}}
		},
		Children: []core.Node{
			theme.Icon(lucide.Monitor, 21, func() core.Color { return remoteTheme(cx).Text }),
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
				core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 16, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(func() core.Color { return remoteTheme(cx).Text })},
				theme.Textf(words, 13, ui.Regular, func() core.Color {
					if c().State == state.RemoteComputerReady {
						return remoteTheme(cx).Live
					}
					return remoteTheme(cx).Dim
				}),
			}},
			theme.Icon(lucide.ChevronRight, 18, func() core.Color { return remoteTheme(cx).Dim }),
		},
	}
}

// remoteComputerName is the name of h, with its address when another computer has the same name (tracked).
func remoteComputerName(cx *core.Scope, app *state.AppState, h state.HostEntry) string {
	if address := hostview.Address(app, h); address != "" {
		return hostview.Name(cx, h) + " · " + address
	}
	return hostview.Name(cx, h)
}

// remoteConnectable are the computers in reach.
func remoteConnectable(cx *core.Scope, app *state.AppState) func() []state.RemoteComputer {
	return core.NewMemoFunc(cx, func() []state.RemoteComputer {
		var out []state.RemoteComputer
		for _, c := range app.RemoteDesktop.Computers.List() {
			if c.Connectable() {
				out = append(out, c)
			}
		}
		return out
	}, nil).Get
}

// remoteComputersRest names the computers that are out of reach, apart from the others, so that nobody looks for one in vain.
func remoteComputersRest(cx *core.Scope, app *state.AppState, color func() core.Color) core.Node {
	offline := func() string {
		var names []string
		for _, c := range app.RemoteDesktop.Computers.List() {
			if !c.Connectable() {
				names = append(names, remoteComputerName(cx, app, c.Host))
			}
		}
		return strings.Join(names, ", ")
	}
	return core.Show{When: func() bool { return offline() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "remote-computers-rest", Style: core.Style{Padding: core.Symmetric(8, 16)}, Children: []core.Node{
			theme.Textf(func() string { return locales.RemoteComputersOffline(cx, offline()) }, 12, ui.Regular, color),
		}}
	}}
}

// remoteComputerWords is the system of c and what stands between the user and its screen.
func remoteComputerWords(cx *core.Scope, c state.RemoteComputer) string {
	words := ""
	switch c.State {
	case state.RemoteComputerChecking:
		words = locales.RemoteComputerChecking(cx)
	case state.RemoteComputerReady:
		words = locales.RemoteComputerReady(cx)
	case state.RemoteComputerOff:
		words = locales.RemoteComputerOff(cx)
		if c.Simulators {
			words = locales.RemoteDesktopSimulators(cx) + " · " + words
		}
	case state.RemoteComputerSimulators:
		words = locales.RemoteDesktopSimulators(cx)
	case state.RemoteComputerNoScreen:
		words = locales.RemoteComputerNoScreen(cx)
	case state.RemoteComputerNeedsGrant:
		words = locales.RemoteComputerNeedsGrant(cx)
	default:
		words = locales.RemoteComputerUnknown(cx)
	}
	switch c.OS {
	case "darwin":
		return "macOS · " + words
	case "windows":
		return "Windows · " + words
	case "linux":
		return "Linux · " + words
	}
	return words
}
