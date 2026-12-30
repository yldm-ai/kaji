package pages

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var emptyHostPressure protocol.HostPressure

// pressureKindLabel names a high-load condition in calm, plain words.
func pressureKindLabel(cx *core.Scope, kind string) string {
	switch kind {
	case protocol.PressureCPU:
		return locales.PhHostHighCPU(cx)
	case protocol.PressureDisk:
		return locales.PhHostLowDisk(cx)
	default:
		return locales.PhHostLowMemory(cx)
	}
}

// hostLoadStatus reports whether node n should show a quiet load status line, returning the resource kind and whether it is critical.
func hostLoadStatus(app *state.AppState, n state.Node) (kind string, severe bool, ok bool) {
	if !n.Online || app.Resources.HostDismissed(n.ID) {
		return "", false, false
	}
	if n.ID == app.ActiveHostID.Get() {
		if p := app.Resources.Notice(); p != nil {
			return p.Kind, p.Severity == protocol.PressureSevere, true
		}
	}
	best := hostview.Fine
	pick := func(k string, lvl hostview.Level) {
		if lvl > best {
			best, kind = lvl, k
		}
	}
	if m := n.Machine; m != nil {
		if d, hasDisk := m.LowestDiskFree(); hasDisk {
			pick(protocol.PressureDisk, hostview.DiskUse(d).Level())
		}
	}
	pick(protocol.PressureMemory, hostview.Memory(n).Level())
	pick(protocol.PressureCPU, hostview.CPU(n).Level())
	if best == hostview.Fine {
		return "", false, false
	}
	return kind, best == hostview.Critical, true
}

// hostAlertBar is a quiet single-line load status inside one host's Liquid Glass card, with a direct dismiss button and a clear options trigger.
func hostAlertBar(cx *core.Scope, app *state.AppState, item func() state.Node, onMenu func(string)) core.Node {
	colors := phone.ColorsOf(cx)
	hostID := core.Untracked(cx, item).ID
	shown := func() bool {
		_, _, ok := hostLoadStatus(app, item())
		return ok
	}
	label := func() string {
		k, _, _ := hostLoadStatus(app, item())
		return pressureKindLabel(cx, k)
	}
	dotColor := func() core.Color {
		_, severe, _ := hostLoadStatus(app, item())
		if severe {
			return colors.Danger()
		}
		return colors.Waiting()
	}
	return core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
		return core.Group{
			core.View{Style: core.Style{Height: core.Pt(1), FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(colors.Line)},
			core.View{
				TestID: "host-alert-" + hostID,
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: 16, Right: 4}, Gap: 8},
				Children: []core.Node{
					core.View{
						Style:     core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink},
						StyleFunc: theme.Filled(dotColor),
					},
					phone.Label(label, phone.TypeMeta.Merge(core.Style{FontWeight: ui.Medium, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Muted, 1),
					phone.IconButton{
						TestID: "host-alert-menu-" + hostID,
						Icon:   lucide.Ellipsis,
						Size:   18,
						Label:  func() string { return locales.PhHostAlertOptions(cx) },
						Tint:   colors.Muted,
						OnPress: func() {
							onMenu(hostID)
						},
					},
					phone.IconButton{
						TestID: "host-alert-close-" + hostID,
						Icon:   lucide.X,
						Size:   17,
						Label:  func() string { return locales.PhHostAlertDismiss(cx) },
						Tint:   colors.Faint,
						OnPress: func() {
							app.Resources.DismissHost(hostID, state.PressureHideDismiss)
						},
					},
				},
			},
		}
	}}
}

// hostAlertSheet is the single Liquid Glass options sheet for a host's load status line, mounted at page level outside glass cards.
func hostAlertSheet(cx *core.Scope, app *state.AppState, selected *core.Signal[string]) core.Node {
	close := func() { selected.Set("") }
	title := func() string {
		id := selected.Get()
		if id == "" {
			return ""
		}
		for _, n := range app.Nodes.List() {
			if n.ID == id {
				return n.Name
			}
		}
		return id
	}
	return phone.Sheet{
		TestID:  "host-alert-sheet",
		Open:    func() bool { return selected.Get() != "" },
		OnClose: close,
		Title:   title,
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			id := selected.Get()
			if id == "" {
				return nil
			}
			isCurrent := func() bool { return id == app.ActiveHostID.Get() }
			return phone.Actions(cx,
				phone.ActionRow{
					TestID: "host-alert-open-" + id,
					Icon:   lucide.Server,
					Text:   func() string { return locales.PhHostAlertOpen(cx) },
					Push:   true,
					OnPress: func() {
						close()
						navigation.Of(app.Shell).OpenPhoneDetail(navigation.PhoneHost, id)
					},
				},
				phone.ActionRow{
					TestID: "host-alert-dismiss-" + id,
					Icon:   lucide.Check,
					Text:   func() string { return locales.PhHostAlertDismiss(cx) },
					OnPress: func() {
						close()
						app.Resources.DismissHost(id, state.PressureHideDismiss)
					},
				},
				phone.ActionRow{
					TestID: "host-alert-mute-hour-" + id,
					Icon:   lucide.Clock,
					Text:   func() string { return locales.PhHostAlertMuteHour(cx) },
					OnPress: func() {
						close()
						app.Resources.DismissHost(id, state.PressureHideHour)
					},
				},
				core.Show{When: isCurrent, Then: func(cx *core.Scope) core.Node {
					return phone.ActionRow{
						TestID: "host-alert-turn-off-" + id,
						Icon:   lucide.BellOff,
						Text:   func() string { return locales.PhHostAlertTurnOff(cx) },
						OnPress: func() {
							close()
							app.SetHostPressureWarnings(false)
						},
					}
				}},
			)
		})},
	}
}

// PhonePressureLine is a quiet single-line Liquid Glass notice shown on Activity and Workspaces while the active host is under load. Tapping it opens Hosts; tapping close dismisses it and keeps it dismissed.
func PhonePressureLine(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	notice := hostPressure(app)
	dotColor := func() core.Color {
		if notice().Severity == protocol.PressureSevere {
			return colors.Danger()
		}
		return colors.Waiting()
	}
	title := func() string {
		status := pressureKindLabel(cx, notice().Kind)
		if host := phone.HostName(app); host != "" {
			return host + " · " + status
		}
		return status
	}
	return core.View{
		TestID:    "host-pressure-notice",
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Margin: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 8}, MinHeight: core.Pt(phone.Target), Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusGlass)),
		StyleFunc: func() core.Style { return phone.GlassCard(cx, colors) },
		Children: []core.Node{
			base.Button{
				TestID:    "host-pressure-notice-open",
				LabelFunc: title,
				OnPress:   func(core.PressEvent) { navigation.Of(app.Shell).SelectMobileTab(navigation.MobileTabHosts) },
				Style:     phone.Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: 14, Right: 4}}),
				StyleFunc: phone.Pressed(cx),
				Children: []core.Node{
					core.View{
						Style:     core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink},
						StyleFunc: theme.Filled(dotColor),
					},
					phone.Label(title, phone.TypeMeta.Merge(core.Style{FontWeight: ui.Medium, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
					theme.Icon(lucide.ChevronRight, 15, colors.Faint),
				},
			},
			phone.IconButton{
				TestID: "host-pressure-hide",
				Icon:   lucide.X,
				Size:   17,
				Label:  func() string { return locales.PhHostAlertDismiss(cx) },
				Tint:   colors.Faint,
				OnPress: func() {
					app.Resources.DismissNotice(state.PressureHideDismiss)
				},
			},
		},
	}
}

// hostHeavyTasks shows the active host's heaviest process trees on its detail page, each with a Stop action that confirms first.
func hostHeavyTasks(cx *core.Scope, app *state.AppState, node func() state.Node) core.Node {
	colors := phone.ColorsOf(cx)
	notice := hostPressure(app)
	shown := func() bool {
		if node().ID != app.ActiveHostID.Get() {
			return false
		}
		p := app.Resources.Pressure.Get()
		return p != nil && len(p.Heaviest) > 0
	}
	return core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
		return core.Group{
			phone.CardTitle(cx, func() string { return locales.PhHostHeavyTasks(cx) }),
			phone.GlassPanel(cx, "host-heavy-tasks", core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
				core.Each(func() []protocol.ResourceUsage { return notice().Heaviest }, func(u protocol.ResourceUsage) string { return u.Kind + "/" + u.WorkspaceID + "/" + u.ID }, func(cx *core.Scope, item func() protocol.ResourceUsage, _ func() int) core.Node {
					return core.View{TestID: "host-pressure-row-" + item().ID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Margin: core.Edges{Right: -8}}, Children: []core.Node{
						phone.Label(func() string { return item().Name }, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
						phone.Label(func() string { return hostview.PressureAmount(cx, notice().Kind, item()) }, phone.TypeMeta, colors.Faint, 1),
						phone.TextAction(cx, "host-pressure-stop-"+item().ID, func() string { return locales.PressureStop(cx) }, func() { app.Resources.ConfirmEnd(item()) }),
					}}
				}),
			}}),
		}
	}}
}

func hostPressure(app *state.AppState) func() *protocol.HostPressure {
	return func() *protocol.HostPressure {
		if p := app.Resources.Pressure.Get(); p != nil {
			return p
		}
		return &emptyHostPressure
	}
}
