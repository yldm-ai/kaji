package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteOffersSimulators reports whether the view lists the host's simulators in place of a screen: when they were asked for, and on a computer that has no screen of its own.
func remoteOffersSimulators(rd *state.RemoteDesktopState) bool {
	s := st(rd)
	return !rd.Refused() && s != nil && s.Enabled && len(rd.Simulators.List.Get()) > 0 && (rd.SimulatorsPage.Get() || !s.Supported)
}

// remoteSimulatorList is the host's simulators by name. A press shows one, starting it first.
func remoteSimulatorList(cx *core.Scope, rd *state.RemoteDesktopState) core.Node {
	return core.Scroll{
		TestID: "remote-simulator-list",
		Style:  core.Style{Width: core.Pt(320), MaxHeight: core.Pt(360)},
		Children: []core.Node{core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
			core.Each(rd.Simulators.List.Get, func(sim protocol.RemoteSimulator) string { return sim.ID }, func(cx *core.Scope, sim func() protocol.RemoteSimulator, _ func() int) core.Node {
				return remoteSimulatorRow(cx, rd, sim)
			}),
		}}},
	}
}

func remoteSimulatorRow(cx *core.Scope, rd *state.RemoteDesktopState, sim func() protocol.RemoteSimulator) core.Node {
	id := "remote-simulator-row-" + strings.ReplaceAll(core.Untracked(cx, sim).ID, ":", "-")
	unsupported := func() bool { return sim().State == protocol.RemoteSimulatorUnsupported }
	busy := func() bool {
		s := sim().State
		return s == protocol.RemoteSimulatorStarting || s == protocol.RemoteSimulatorStopping
	}
	words := func() string {
		s := sim()
		if s.State == protocol.RemoteSimulatorUnsupported {
			if why := rd.Simulators.UnsupportedReason(cx, s); why != "" {
				return why
			}
			return locales.RemoteSimulatorUnsupported(cx)
		}
		return s.System
	}
	name := func() string { return sim().Name }
	row := core.View{
		TestID:    id,
		Role:      core.RoleButton,
		LabelFunc: func() string { return name() + ", " + words() },
		OnPress: func(core.PressEvent) {
			if !core.Untracked(cx, busy) && !core.Untracked(cx, unsupported) {
				rd.Simulators.Open(core.Untracked(cx, sim))
			}
		},
		Style: core.Style{Transition: motion.Feedback, Active: &core.Style{Opacity: core.Alpha(0.78)}},
		StyleFunc: func() core.Style {
			c := remoteTheme(cx)
			return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(60), Padding: core.Symmetric(10, 16), CornerRadius: 16,
				Background: c.Surface, BorderWidth: 1, BorderColor: c.Hairline, Hover: &core.Style{Background: c.SurfaceHover}}
		},
		Children: []core.Node{
			theme.Icon(lucide.TabletSmartphone, 21, func() core.Color { return remoteTheme(cx).Text }),
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
				core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 16, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(func() core.Color { return remoteTheme(cx).Text })},
				theme.Textf(words, 13, ui.Regular, func() core.Color { return remoteTheme(cx).Dim }),
			}},
			core.Show{When: busy, Then: func(*core.Scope) core.Node {
				return ui.Spinner{Size: 16}
			}},
			core.Show{When: func() bool { return !busy() && !unsupported() }, Then: func(*core.Scope) core.Node {
				return theme.Icon(lucide.ChevronRight, 18, func() core.Color { return remoteTheme(cx).Dim })
			}},
		},
	}
	return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
		row,
		core.Show{When: func() bool { return remoteTinydroidMissing(sim()) }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{AlignItems: core.AlignStart}, Children: []core.Node{remoteTinydroidInstall(cx, id+"-install")}}
		}},
	}}
}
