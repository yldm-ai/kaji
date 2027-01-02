package pages

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneHosts is the Hosts tab: every computer the app knows with its live load.
func PhoneHosts(cx *core.Scope, app *state.AppState) core.Node {
	// A page over the tab hides it, and so does the compose page.
	app.Nodes.Watch(cx, func() bool {
		sh := app.Shell
		return navigation.Of(sh).MobileTab() == navigation.MobileTabHosts && navigation.Of(sh).TabsShown() && !navigation.Of(sh).ComposeOpen.Get()
	})
	nodes := core.NewMemoFunc(cx, func() []state.Node { return hostOrder(app.Nodes.List(), app.ActiveHostID.Get()) }, nil).Get
	some := core.NewMemo(cx, func() bool { return len(nodes()) > 0 }).Get
	alertMenuHost := core.NewSignal(cx, "")
	openAlertMenu := func(id string) { alertMenuHost.Set(id) }
	add := func() string { return locales.PhoneAddComputer(cx) }
	return phone.TabPage(cx, func(cx *core.Scope) core.Node {
		list := phone.Column("hosts-list", core.Show{When: some, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				core.Text{TestID: "hosts-online", ContentFunc: func() string {
					online := 0
					for _, n := range nodes() {
						if n.Online {
							online++
						}
					}
					return locales.PhHostsOnline(cx, strconv.Itoa(online), strconv.Itoa(len(nodes())))
				}, Style: phone.TypeMeta.Merge(core.Style{Padding: core.Symmetric(0, phone.Inset)}), StyleFunc: func() core.Style { return core.Style{Color: phone.ColorsOf(cx).Muted()} }},
				phone.Pad(12, core.Each(nodes, func(n state.Node) string { return n.ID }, func(cx *core.Scope, item func() state.Node, _ func() int) core.Node {
					return hostCard(cx, app, item, openAlertMenu)
				})),
				phone.GlassRows(cx, "", phone.ActionRow{TestID: "hosts-tab-add", Icon: lucide.Plus, Text: add, OnPress: app.OpenAddHost}),
			}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Group{
				// A computer that is dialed and not saved yet is worth a word before the page calls itself empty.
				phone.Unreached(cx, app),
				phone.Empty(cx, "hosts-empty", lucide.Server, func() string { return locales.PhHostsEmpty(cx) }, func() string { return locales.PhHostsEmptyDetail(cx) },
					phone.Button{TestID: "hosts-tab-add", Kind: phone.Primary, Icon: lucide.Plus, Text: add, OnPress: app.OpenAddHost}),
			}
		}})
		list.OnRefresh = app.Nodes.Refresh
		list = phone.KeepOffset(cx, list)
		return core.View{TestID: "hosts-surface", Style: phone.Fill, Children: []core.Node{
			phone.TabHeader(cx, app, func() string { return locales.SettingsHosts(cx) }),
			phone.UnderBar(cx, list, phone.Barred(app)),
			hostAlertSheet(cx, app, alertMenuHost),
		}}
	})
}

// hostOrder puts the current host first and leaves the others in their order, so a card never moves because its computer comes or goes.
func hostOrder(nodes []state.Node, current string) []state.Node {
	i := slices.IndexFunc(nodes, func(n state.Node) bool { return n.ID == current })
	if i <= 0 {
		return nodes
	}
	return slices.Concat(nodes[i:i+1], nodes[:i], nodes[i+1:])
}

// savedHost is the paired computer with id, false for one that only the current host links to (tracked).
func savedHost(app *state.AppState, id string) (state.HostEntry, bool) {
	hosts := app.Hosts.Get()
	if i := slices.IndexFunc(hosts, func(h state.HostEntry) bool { return h.ID == id }); i >= 0 {
		return hosts[i], true
	}
	return state.HostEntry{}, false
}

// computer is the computer with id as the app connects to it, paired or linked (tracked).
func computer(app *state.AppState, id string) (state.HostEntry, bool) {
	all := app.Computers()
	if i := slices.IndexFunc(all, func(h state.HostEntry) bool { return h.ID == id }); i >= 0 {
		return all[i], true
	}
	return state.HostEntry{}, false
}

// hostWords returns what the computer of n does, or since when it does not answer.
func hostWords(cx *core.Scope, app *state.AppState, node func() state.Node) func() string {
	now := usageview.MinuteClock(cx)
	return func() string {
		n := node()
		if n.ID == app.ActiveHostID.Get() && app.ActiveHostNeedsPairing() {
			return locales.PhonePairNeeded(cx, n.Name)
		}
		if n.Phase == state.NodeOffline || n.Phase == state.NodeChecking {
			if h, ok := savedHost(app, n.ID); ok && !hostview.StateOf(app, h).Online {
				return hostview.Words(cx, app, h, now.Get())
			}
		}
		return phonePhaseWords(cx, n.Phase)
	}
}

// phonePhaseWords translates daemon phases into plain language on the phone.
func phonePhaseWords(cx *core.Scope, p state.NodePhase) string {
	if p == state.NodeDraining {
		return locales.PhHostStatusFinishing(cx)
	}
	return hostview.PhaseWords(cx, p)
}

// phonePlacementWords describes task availability in plain language without scheduler jargon.
// When onCard is true, resource-pressure reasons are omitted because the card's meters and quiet status line already show them.
func phonePlacementWords(cx *core.Scope, p protocol.PlacementHost, onCard bool) string {
	switch p.Reason {
	case "":
		if onCard {
			return ""
		}
		return hostview.PlacementWords(cx, p)
	case protocol.PlacementCPU:
		if onCard {
			return ""
		}
		return locales.PhHostHighCPU(cx)
	case protocol.PlacementMemory:
		if onCard {
			return ""
		}
		return locales.PhHostLowMemory(cx)
	case protocol.PlacementDisk:
		if onCard {
			return ""
		}
		return locales.PhHostLowDisk(cx)
	case protocol.PlacementOff, protocol.PlacementControlOnly:
		return locales.PhHostTasksPaused(cx)
	case protocol.PlacementDraining:
		return locales.PhHostTasksRestarting(cx)
	case protocol.PlacementSessions, protocol.PlacementNoSlot:
		return locales.PhHostTasksBusy(cx)
	case protocol.PlacementOutdated:
		return locales.PhHostTasksNeedsUpdate(cx)
	case protocol.PlacementTaint, protocol.PlacementLabels:
		return locales.PhHostTasksRestricted(cx)
	case state.NodeNotLinked:
		return locales.PhHostTasksNotLinked(cx)
	default:
		return locales.PhHostTasksNotReady(cx)
	}
}

// hostPlace says that n is the current host, through which one it is linked, or how it is reached. One of several with the same name says its address instead.
func hostPlace(cx *core.Scope, app *state.AppState, n state.Node) string {
	if n.Hub {
		if address := hostview.LinkedAddress(app, protocol.ConnectedHost{ID: n.ID, Name: n.Name, URL: n.URL}); address != "" {
			return address
		}
	}
	switch {
	case n.Through != "":
		return locales.PhHostLinked(cx, app.LinkedBy(n))
	case n.Hub:
		return locales.PhHostLinked(cx, phone.HostName(app))
	case n.ID == app.ActiveHostID.Get():
		if h, ok := savedHost(app, n.ID); ok {
			if hostPort, _, parsed := state.URLHost(h.URL); parsed && hostPort != "" {
				return locales.PhHostCurrent(cx) + " · " + hostPort
			}
		}
		return locales.PhHostCurrent(cx)
	}
	h, ok := savedHost(app, n.ID)
	if !ok {
		return ""
	}
	if address := hostview.Address(app, h); address != "" {
		return address
	}
	return hostview.Via(cx, h)
}

// loadTones are the tones of the levels of a reading.
var loadTones = map[hostview.Level]phone.LoadTone{hostview.High: phone.LoadHigh, hostview.Critical: phone.LoadCritical}

// diskMeter shows how full the disk is that disk returns, false for none.
func diskMeter(cx *core.Scope, id string, label func() string, disk func() (protocol.DiskStatus, bool), note func(protocol.DiskStatus) string) phone.Meter {
	use := func() hostview.Reading {
		d, _ := disk()
		return hostview.DiskUse(d)
	}
	return phone.Meter{
		TestID: id,
		Label:  label,
		Value:  func() string { return hostview.Percent(100 * max(use().Share(), 0)) },
		Share:  func() float64 { return use().Share() },
		Tone:   func() phone.LoadTone { return loadTones[use().Level()] },
		Note: func() string {
			if d, ok := disk(); ok && d.Total > 0 {
				return note(d)
			}
			return ""
		},
	}
}

// hostCard is one computer in the list: how it is, how busy it is, the room on its fullest disk and its sessions. One that does not answer is a short card with its name and since when.
func hostCard(cx *core.Scope, app *state.AppState, item func() state.Node, onAlertMenu func(string)) core.Node {
	colors := phone.ColorsOf(cx)
	id := "host-card-" + core.Untracked(cx, item).ID
	name := func() string { return item().Name }
	words, place := hostWords(cx, app, item), func() string { return hostPlace(cx, app, item()) }
	// The meters stand there from the start, so the cards below keep their place when the first answer comes.
	load := func() bool { n := item(); return n.Machine != nil || n.Phase == state.NodeChecking && n.Status == nil }
	sessions := func() string { return hostview.Sessions(cx, asListed(app, item())) }
	// Only what keeps automatic tasks away (beyond live load) is worth a plain note here.
	held := func() string {
		if p := item().Placement; p != nil && p.Reason != "" {
			return phonePlacementWords(cx, *p, true)
		}
		return ""
	}
	trouble := func() string { return item().Error }

	var meters []phone.Meter
	for _, r := range hostview.Metrics {
		// The load average says little beside the CPU, and has its place on the computer's page.
		if r.ID == "load" {
			continue
		}
		meters = append(meters, phone.Meter{
			TestID: id + "-" + r.ID,
			Label:  func() string { return r.Label(cx) },
			Value:  func() string { return r.Last(item()) },
			Share:  func() float64 { return r.Read(item()).Share() },
			Tone:   func() phone.LoadTone { return loadTones[r.Read(item()).Level()] },
			Note:   func() string { return r.Short(cx, item()) },
		})
	}
	meters = append(meters, diskMeter(cx, id+"-disk", func() string { return locales.PhHostStorage(cx) }, func() (protocol.DiskStatus, bool) {
		if m := item().Machine; m != nil {
			return m.LowestDiskFree()
		}
		return protocol.DiskStatus{}, false
	}, func(d protocol.DiskStatus) string { return locales.PhHostFree(cx, state.FormatBytes(d.Free)) }))
	var nodes []core.Node
	for _, m := range meters {
		nodes = append(nodes, m)
	}
	return phone.LoadCard{
		TestID: id, Name: name, Status: words, Detail: place,
		StatusTint: func() core.Color { return hostview.PhaseColor(cx, item().Phase) },
		Meters:     nodes, HasMeters: load,
		Foot: []core.Node{
			core.Show{When: func() bool { return trouble() != "" }, Then: func(*core.Scope) core.Node {
				return phone.Label(trouble, phone.TypeMeta, func() core.Color {
					if item().Phase == state.NodeFailed {
						return colors.Danger()
					}
					return colors.Muted()
				}, 2)
			}},
			phone.Facts(cx, phone.Fact{Icon: lucide.MessagesSquare, Text: sessions}, phone.Fact{Icon: lucide.Route, Text: held}),
		},
		Alert:   hostAlertBar(cx, app, item, onAlertMenu),
		Current: func() bool { return item().ID == app.ActiveHostID.Get() },
		OnPress: func() { navigation.Of(app.Shell).OpenPhoneDetail(navigation.PhoneHost, core.Untracked(cx, item).ID) },
		Label: func() string {
			parts := []string{name(), words(), place(), trouble()}
			if load() {
				for _, m := range meters {
					parts = append(parts, m.Spoken())
				}
			}
			return phone.Spoken(append(parts, sessions(), held())...)
		},
	}
}

// asListed is n with as many sessions at work as the lists of the phone count there (tracked). The daemon also counts a turn that waits for an answer, and leaves out one that waits for its usage limit.
func asListed(app *state.AppState, n state.Node) state.Node {
	if running, ok := app.RunningOn(n.ID); ok && n.Status != nil {
		st := *n.Status
		st.RunningSessions = running
		n.Status = &st
	}
	return n
}

// placementLoad is what the daemon counts for the tasks it is given automatically, false while it has not told.
func placementLoad(n state.Node) (protocol.HostLoad, bool) {
	if n.Placement == nil || n.Placement.Load == nil {
		return protocol.HostLoad{}, false
	}
	return *n.Placement.Load, true
}
