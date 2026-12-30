package screens

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const tinydroidGuide = "https://github.com/sgelas/tinydroid#get-it"

// remoteSimulators is the menu of the simulators installed on the host: a press shows one, starting it first, and the button of a running one shuts it down.
func remoteSimulators(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	sims := rd.Simulators
	open := core.NewSignal(cx, false)
	// leaving is the one to confirm, as something else may be using it.
	leaving := core.NewSignalFunc(cx, (*protocol.RemoteSimulator)(nil), nil)
	name := ""
	cx.Effect(func() {
		if st := rd.Status.Get(); rd.Open.Get() && st != nil && st.Enabled {
			cx.Untrack(sims.Load)
		}
	})
	// listed is nothing while remote control is off or this device cannot manage the host, as the host then refuses what was listed before.
	listed := func() []protocol.RemoteSimulator {
		if !remoteSimulatorsEnabled(app) || !rd.CanManage() {
			return nil
		}
		return sims.List.Get()
	}
	shutDown := func(sim protocol.RemoteSimulator) {
		open.Set(false)
		if sim.Started {
			sims.ShutDown(sim, false)
			return
		}
		leaving.Set(&sim)
	}
	return core.Show{
		When: rd.Connected,
		Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				motion.Menu{
					TestID:    "remote-desktop-simulators",
					LabelFunc: func() string { return locales.RemoteDesktopSimulators(cx) },
					Align:     core.AlignEnd,
					MaxHeight: 420,
					Face:      remoteRoundFace(cx, lucide.TabletSmartphone),
					Open:      open.Get,
					OnOpenChange: func(is bool, _ base.Reason) {
						open.Set(is)
						if is {
							sims.Load()
						}
					},
					Children: []core.Node{
						core.Show{When: func() bool { return len(listed()) == 0 }, Then: func(cx *core.Scope) core.Node {
							return remoteSimulatorsEmpty(cx, app)
						}},
						core.Each(listed, func(sim protocol.RemoteSimulator) string { return sim.ID }, func(cx *core.Scope, sim func() protocol.RemoteSimulator, _ func() int) core.Node {
							return remoteSimulatorItem(cx, rd, sim, shutDown)
						}),
					},
				},
				motion.AlertDialog{
					TestID: "remote-simulator-foreign",
					Open:   func() bool { return leaving.Get() != nil },
					TitleFunc: func() string {
						// The name stays while the dialog closes.
						if sim := leaving.Get(); sim != nil {
							name = sim.Name
						}
						return name
					},
					DescriptionFunc: func() string { return locales.RemoteSimulatorForeign(cx) },
					OnOpenChange: func(is bool, _ base.Reason) {
						if !is {
							leaving.Set(nil)
						}
					},
					Actions: []ui.AlertAction{
						{TestID: "remote-simulator-foreign-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { leaving.Set(nil) }},
						{TestID: "remote-simulator-foreign-go", TextFunc: func() string { return locales.RemoteSimulatorShutDown(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: func() {
							if sim := leaving.GetUntracked(); sim != nil {
								sims.ShutDown(*sim, true)
							}
							leaving.Set(nil)
						}},
					},
				},
			}}
		},
	}
}

// remoteSimulatorsEnabled reports whether remote control, which simulators need, is on (tracked).
func remoteSimulatorsEnabled(app *state.AppState) bool {
	if st := app.RemoteDesktop.Status.Get(); st != nil {
		return st.Enabled
	}
	return app.DaemonConfig.Get().RemoteDesktop
}

// remoteSimulatorsEmpty is what the menu says when it has no simulator to offer, and how to get one.
func remoteSimulatorsEmpty(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	canManage := rd.CanManage
	off := func() bool { return !remoteSimulatorsEnabled(app) }
	return core.View{
		TestID: "remote-simulators-empty",
		Style:  core.Style{Padding: core.Edges{Left: 12, Right: 12, Top: 10, Bottom: 10}, Gap: 8},
		Children: []core.Node{
			core.Text{
				TestID: "remote-simulators-empty-text",
				ContentFunc: func() string {
					switch {
					case !canManage():
						return locales.RemoteDesktopNoPermission(cx, app.ActiveHostName(), locales.AccessPresetOwner(cx))
					case off():
						return locales.RemoteSimulatorsNeedsRemoteDesktop(cx)
					case !rd.Simulators.Loaded.Get():
						return locales.RemoteSimulatorsLoading(cx)
					}
					return locales.RemoteSimulatorsNone(cx)
				},
				Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted),
			},
			core.Show{When: func() bool { return off() && canManage() }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "remote-simulators-enable", TextFunc: func() string { return locales.RemoteDesktopEnable(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { rd.SetEnabled(true) }}
			}},
		},
	}
}

// remoteTinydroidMissing reports whether sim is a Tinydroid that runs once its program or system image is on the host.
func remoteTinydroidMissing(sim protocol.RemoteSimulator) bool {
	return sim.State == protocol.RemoteSimulatorUnsupported && (sim.ReasonCode == protocol.RemoteSimulatorNoProgram || sim.ReasonCode == protocol.RemoteSimulatorNoImage)
}

// remoteTinydroidInstall opens how to get Tinydroid. Installing it is up to the user.
func remoteTinydroidInstall(cx *core.Scope, testID string) core.Node {
	return motion.Action{TestID: testID, Icon: lucide.ExternalLink, TextFunc: func() string { return locales.RemoteSimulatorsInstallTinydroid(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { cx.OpenURL(tinydroidGuide, nil) }}
}

func remoteSimulatorItem(cx *core.Scope, rd *state.RemoteDesktopState, sim func() protocol.RemoteSimulator, shutDown func(protocol.RemoteSimulator)) core.Node {
	id := "remote-simulator-" + strings.ReplaceAll(sim().ID, ":", "-")
	muted := ui.ColorsOf(cx).Muted
	is := func(states ...string) func() bool {
		return func() bool { return slices.Contains(states, sim().State) }
	}
	busy := is(protocol.RemoteSimulatorStarting, protocol.RemoteSimulatorStopping)
	unsupported := is(protocol.RemoteSimulatorUnsupported)
	reason := func() string { return rd.Simulators.UnsupportedReason(cx, sim()) }
	endpointDetail := func() string {
		s := sim()
		var parts []string
		if addr := rd.Simulators.ADBAddr(s); addr != "" {
			parts = append(parts, "ADB "+addr)
		}
		if url := rd.Simulators.WebURL(s); url != "" {
			parts = append(parts, url)
		}
		return strings.Join(parts, " · ")
	}
	return core.View{Children: []core.Node{
		motion.MenuItem{
			TestID:   id,
			TextFunc: func() string { return sim().Name },
			Checked:  func() bool { return sim().DisplayID != 0 && sim().DisplayID == rd.DisplayID.Get() },
			Disabled: func() bool { return busy() || unsupported() },
			OnSelect: func() { rd.Simulators.Open(sim()) },
			Trailing: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Margin: core.Edges{Left: 16}, FlexShrink: core.NoShrink}, Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						if unsupported() {
							return locales.RemoteSimulatorUnsupported(cx)
						}
						return sim().System
					},
					MaxLines:  1,
					Style:     ui.TypeCaption,
					StyleFunc: theme.Colored(muted),
				},
				core.Show{When: func() bool { return !unsupported() }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
						core.Show{When: busy, Then: func(*core.Scope) core.Node {
							return ui.Spinner{TestID: id + "-busy", Size: 14, LineWidth: 2, Tint: muted}
						}},
						core.Show{When: is(protocol.RemoteSimulatorOn), Then: func(cx *core.Scope) core.Node {
							return motion.IconButton{TestID: id + "-off", Icon: lucide.Power, Size: 26, LabelFunc: func() string { return locales.RemoteSimulatorShutDown(cx) }, OnPress: func() { shutDown(sim()) }}
						}},
					}}
				}},
			}},
		},
		core.Show{
			When: func() bool { return reason() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: id + "-reason",
					Style:  core.Style{Padding: core.Edges{Left: 12, Right: 12, Bottom: 6}},
					Children: []core.Node{
						core.Text{ContentFunc: reason, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(muted)},
					},
				}
			},
		},
		core.Show{
			When: func() bool { return remoteTinydroidMissing(sim()) },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Padding: core.Edges{Left: 12, Right: 12, Bottom: 8}, AlignItems: core.AlignStart},
					Children: []core.Node{
						remoteTinydroidInstall(cx, id+"-install"),
					},
				}
			},
		},
		core.Show{
			When: func() bool { return is(protocol.RemoteSimulatorOn)() && endpointDetail() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: id + "-detail",
					Style:  core.Style{Padding: core.Edges{Left: 12, Right: 12, Bottom: 6}},
					Children: []core.Node{
						core.Text{ContentFunc: endpointDetail, Style: core.Style{FontSize: 11, FontFamily: ui.Mono}, StyleFunc: theme.Colored(muted)},
					},
				}
			},
		},
	}}
}
