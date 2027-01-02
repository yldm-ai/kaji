package pages

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneHostPage is the load of the state.Node id and what can be done with it.
func PhoneHostPage(cx *core.Scope, app *state.AppState, id string) core.Node {
	top := func() bool {
		return navigation.Of(app.Shell).PhoneTop().Same(navigation.PhoneRoute{Page: navigation.PhoneHost, ID: id})
	}
	app.Nodes.Watch(cx, func() bool { return top() && !navigation.Of(app.Shell).ComposeOpen.Get() })
	// The page keeps what it last said of a computer that is gone, as it still slides away then.
	last := state.Node{ID: id, Name: id}
	listed := false
	node := core.NewMemoFunc(cx, func() state.Node {
		n, ok := app.Nodes.Node(id)
		if ok {
			last = n
		}
		listed = ok
		return last
	}, nil).Get
	// The links of a computer are unknown while it does not answer, so one of them is gone only when it does.
	gone := core.NewMemo(cx, func() bool { n := node(); return !listed && top() && (!n.Hub || phone.Online(app)) }).Get
	name := func() string { return node().Name }
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "host-page", Style: phone.Fill, Children: []core.Node{
			phone.PushHeader{Title: name, Detail: func() string {
				// The status card says that it needs an update, where nothing cuts it.
				n := node()
				n.NeedsUpdate = false
				return hostview.About(cx, n)
			}, Back: phone.Back(cx, app), Trailing: core.Show{When: func() bool {
				_, saved := savedHost(app, id)
				return saved
			}, Then: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "host-settings", Icon: lucide.Settings, Label: func() string { return locales.PhHostSettings(cx) }, OnPress: func() { navigation.Of(app.Shell).OpenPhoneDetail(navigation.PhoneSettingsDetail, "host:"+id) }}
			}}},
			core.Show{When: gone, Then: func(cx *core.Scope) core.Node {
				return phone.Empty(cx, "host-gone", lucide.ServerOff, func() string { return locales.PhHostGone(cx) }, func() string { return locales.PhHostGoneDetail(cx) })
			}, Else: func(cx *core.Scope) core.Node {
				list := phone.Column("host-page-list", hostStatus(cx, app, node), hostHeavyTasks(cx, app, node), hostCharts(cx, node), hostDisks(cx, node), hostWork(cx, app, node), hostTasks(cx, node))
				list.OnRefresh = app.Nodes.Refresh
				return phone.UnderBar(cx, list)
			}},
		}}
	})
}

// hostStatus says how the computer is and offers what to do with it first.
func hostStatus(cx *core.Scope, app *state.AppState, node func() state.Node) core.Node {
	colors := phone.ColorsOf(cx)
	words := hostWords(cx, app, node)
	place := func() string { return hostPlace(cx, app, node()) }
	tint := func() core.Color { return hostview.PhaseColor(cx, node().Phase) }
	// The reason comes from the daemon, or for the current host from the connection that failed.
	trouble := func() string {
		n := node()
		if n.Error == "" && n.Phase == state.NodeOffline && n.ID == app.ActiveHostID.Get() {
			return app.ConnHelp.Get()
		}
		return n.Error
	}
	line := func(text func() string, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(text, phone.TypeMeta, tint, 0)
		}}
	}
	return phone.GlassPanel(cx, "host-status",
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(tint)},
			phone.Label(words, phone.TypeName.Merge(phone.Grow), colors.Text, 2),
		}},
		core.View{Style: core.Style{Gap: 4, Margin: core.Edges{Left: 20}}, Children: []core.Node{
			line(place, colors.Muted),
			line(trouble, func() core.Color {
				if node().Phase == state.NodeFailed {
					return colors.Danger()
				}
				return colors.Muted()
			}),
			line(func() string {
				if node().NeedsUpdate {
					return locales.MachineNeedsUpdate(cx)
				}
				return ""
			}, colors.Waiting),
			line(func() string {
				if node().Phase == state.NodeOffline {
					return locales.PhHostNoLoad(cx)
				}
				return ""
			}, colors.Faint),
		}},
		hostAction(cx, app, node),
	)
}

// hostAction is what moves work forward on this computer: a session on it. The current one is dialed again first when it does not answer. The app stays connected where it is.
func hostAction(cx *core.Scope, app *state.AppState, node func() state.Node) core.Node {
	current := func() bool { return node().ID == app.ActiveHostID.Get() }
	known := func() bool { _, ok := computer(app, node().ID); return ok }
	button := func(b phone.Button) core.Node {
		return core.View{Style: core.Style{Margin: core.Edges{Top: 14}}, Children: []core.Node{b}}
	}
	return core.Show{When: current, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return app.ShownStatus() == "connected" }, Then: func(cx *core.Scope) core.Node {
			return button(phone.Button{TestID: "host-start", Kind: phone.Primary, Icon: lucide.SquarePen, Text: func() string { return locales.PhHostStart(cx) }, OnPress: func() {
				app.Home.SendTo(core.Untracked(cx, node).ServerID)
				navigation.Of(app.Shell).OpenCompose(navigation.ComposeTarget{})
			}})
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: app.ActiveHostNeedsPairing, Then: func(cx *core.Scope) core.Node {
				return button(phone.Button{TestID: "host-pair", Kind: phone.Primary, Icon: lucide.Link, Text: func() string { return locales.PhonePairAgain(cx) }, OnPress: app.OpenAddHost})
			}, Else: func(cx *core.Scope) core.Node {
				return button(phone.Button{TestID: "host-reconnect", Kind: phone.Primary, Icon: lucide.RefreshCw, Text: func() string { return locales.PhoneReconnect(cx) }, Busy: func() bool { return app.ConnStatus.Get() == "connecting" }, OnPress: app.Reconnect})
			}}
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return known() && node().Online && node().Phase != state.NodeUpdating }, Then: func(cx *core.Scope) core.Node {
			return button(phone.Button{TestID: "host-start", Kind: phone.Primary, Icon: lucide.SquarePen, Text: func() string { return locales.PhHostStart(cx) }, OnPress: func() {
				app.StartWorkOn(core.Untracked(cx, node).ID)
			}})
		}}
	}}
}

// hostCharts are the readings of the last minute, which gather while the page is shown.
func hostCharts(cx *core.Scope, node func() state.Node) core.Node {
	return core.Show{When: func() bool { return node().Machine != nil }, Then: func(cx *core.Scope) core.Node {
		var charts []core.Node
		for _, r := range hostview.Metrics {
			charts = append(charts, phone.LoadChart{
				TestID:   "host-chart-" + r.ID,
				Label:    func() string { return r.Label(cx) },
				Value:    func() string { return r.Last(node()) },
				Note:     func() string { return r.Long(cx, node()) },
				Values:   func() []float64 { return r.Read(node()).Values },
				Top:      func() float64 { return r.Read(node()).Top },
				Capacity: state.NodeHistory,
				Tone:     func() phone.LoadTone { return loadTones[r.Read(node()).Level()] },
			})
		}
		charts = append(charts, core.Show{When: func() bool { return node().Machine != nil && node().Machine.NetworkTraffic != nil }, Then: func(cx *core.Scope) core.Node {
			traffic := func() protocol.Traffic {
				if m := node().Machine; m != nil && m.NetworkTraffic != nil {
					return *m.NetworkTraffic
				}
				return protocol.Traffic{}
			}
			values := func() []float64 { n := node(); return networkTotal(n.NetworkIn, n.NetworkOut) }
			return phone.LoadChart{
				TestID: "host-chart-network",
				Label:  func() string { return locales.NodeNetwork(cx) },
				Value:  func() string { return hostview.Rate(cx, traffic().In+traffic().Out) },
				Note: func() string {
					return locales.NodeReceived(cx) + " " + hostview.Rate(cx, traffic().In) + "\n" + locales.NodeSent(cx) + " " + hostview.Rate(cx, traffic().Out)
				},
				Values:   values,
				Top:      func() float64 { return hostview.TrafficTop(values()) },
				Capacity: state.NodeHistory,
			}
		}})
		return core.Group{phone.CardTitle(cx, func() string { return locales.PhHostLastMinute(cx) }), phone.GlassPanel(cx, "host-load", core.View{Style: core.Style{Gap: 18}, Children: charts})}
	}}
}

// networkTotal adds up what was received and sent at each reading, from the newest back.
func networkTotal(in, out []float64) []float64 {
	n := min(len(in), len(out))
	total := make([]float64, n)
	for i := range total {
		total[i] = in[len(in)-n+i] + out[len(out)-n+i]
	}
	return total
}

// hostTasks says whether the computer takes the tasks that are placed automatically and how much of its limits they use.
func hostTasks(cx *core.Scope, node func() state.Node) core.Node {
	load := func() protocol.HostLoad { l, _ := placementLoad(node()); return l }
	return core.Show{When: func() bool { return node().Placement != nil }, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		words := func() string {
			if p := node().Placement; p != nil {
				return phonePlacementWords(cx, *p, false)
			}
			return ""
		}
		count := func(id string, icon phone.Icon, label func(*core.Scope) string, value func() string) core.Node {
			return hostFact{TestID: id, Icon: icon, Text: func() string { return label(cx) }, Value: value}
		}
		return core.Group{phone.CardTitle(cx, func() string { return locales.PhHostTasks(cx) }), phone.GlassRows(cx, "host-tasks",
			hostFact{TestID: "host-tasks-state", Icon: lucide.Route, Text: words, Value: func() string { return hostview.FreeSlots(cx, load()) }},
			core.Show{When: func() bool { _, ok := placementLoad(node()); return ok }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.View{Style: core.Style{Padding: core.Symmetric(12, phone.Inset)}, Children: []core.Node{phone.Meter{
						TestID: "host-tasks-limits",
						Label:  func() string { return locales.PhHostCapacity(cx) },
						Value:  func() string { return hostview.Percent(100 * load().Score) },
						Share:  func() float64 { return max(load().Score, 0) },
						Tone: func() phone.LoadTone {
							if load().Score >= 1 {
								return phone.LoadHigh
							}
							return phone.LoadCalm
						},
					}, phone.Label(func() string {
						c := load().Caps
						return locales.PlacementLimits(cx, hostview.Percent(float64(c.MaxCPUPercent)), hostview.Percent(float64(c.MaxMemoryPercent)), state.FormatBytes(uint64(c.MinFreeDiskGB)<<30))
					}, phone.TypeMeta.Merge(core.Style{Margin: core.Edges{Top: 8}}), colors.Muted, 0)}},
					phone.Hairline(cx, phone.Inset),
					count("host-tasks-running", lucide.Bot, locales.PhHostRunning, func() string {
						return locales.PlacementSessions(cx, strconv.Itoa(load().Running+load().Reserved), strconv.Itoa(load().Caps.MaxSessions))
					}),
					phone.Hairline(cx, phone.LabelEdge),
					count("host-tasks-queued", lucide.ListOrdered, locales.PhHostQueued, func() string { return strconv.Itoa(load().Queued) }),
				}
			}},
		)}
	}}
}

// hostDisks shows how full each disk is, with its path where there are several.
func hostDisks(cx *core.Scope, node func() state.Node) core.Node {
	disks := func() []protocol.DiskStatus {
		m := node().Machine
		if m == nil {
			return nil
		}
		var out []protocol.DiskStatus
		for _, d := range m.Disks {
			// A disk that was not read has no size.
			if d.Total > 0 {
				out = append(out, d)
			}
		}
		return out
	}
	return core.Show{When: func() bool { return len(disks()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return hostBelow(phone.GlassPanel(cx, "host-disks", core.View{Style: core.Style{Gap: 18}, Children: []core.Node{
			core.Each(disks, func(d protocol.DiskStatus) string { return d.Role + "\x00" + d.Path }, func(cx *core.Scope, disk func() protocol.DiskStatus, _ func() int) core.Node {
				// A meter grows along a row.
				return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{diskMeter(cx, "host-disk-"+core.Untracked(cx, disk).Role, func() string {
					if len(disks()) < 2 {
						return locales.PhHostStorage(cx)
					}
					return locales.PhHostStorage(cx) + " · " + disk().Path
				}, func() (protocol.DiskStatus, bool) { return disk(), true }, func(d protocol.DiskStatus) string {
					return locales.PhHostFree(cx, state.FormatBytes(d.Free)) + " · " + locales.NodeMemoryOf(cx, state.FormatBytes(d.Total-min(d.Free, d.Total)), state.FormatBytes(d.Total))
				})}}
			}),
			core.Show{When: func() bool { return node().Machine != nil && node().Machine.DiskTraffic != nil }, Then: func(cx *core.Scope) core.Node {
				words := func() string {
					m := node().Machine
					if m == nil || m.DiskTraffic == nil {
						return ""
					}
					return locales.NodeDiskRead(cx) + " " + hostview.Rate(cx, m.DiskTraffic.In) + " · " + locales.NodeDiskWritten(cx) + " " + hostview.Rate(cx, m.DiskTraffic.Out)
				}
				line := phone.Label(words, core.Style{FontSize: 12, LineHeight: 16, FontVariant: core.FontTabularNums}, phone.ColorsOf(cx).Faint, 0)
				// It goes on with the note of the meter above, closer than two meters are.
				return core.View{TestID: "host-disk-traffic", Style: core.Style{Margin: core.Edges{Top: -14}}, Children: []core.Node{line}}
			}},
		}}))
	}}
}

// hostWork counts what the computer holds now: its sessions, the processes they run in and its terminals.
func hostWork(cx *core.Scope, app *state.AppState, node func() state.Node) core.Node {
	return core.Show{When: func() bool { return node().Status != nil }, Then: func(cx *core.Scope) core.Node {
		stat := func(id string, label func(*core.Scope) string, count func(protocol.DaemonStatus) int) core.Node {
			return phone.Stat{TestID: id, Label: func() string { return label(cx) }, Value: func() string {
				if st := asListed(app, node()).Status; st != nil {
					return strconv.Itoa(count(*st))
				}
				return ""
			}}
		}
		return hostBelow(phone.GlassPanel(cx, "host-work", core.View{Style: core.Style{Direction: core.Row, Gap: 12}, Children: []core.Node{
			stat("host-sessions", locales.PhWorkSessions, func(st protocol.DaemonStatus) int { return st.Sessions }),
			stat("host-running", locales.PhHostRunning, func(st protocol.DaemonStatus) int { return st.RunningSessions }),
			core.Show{When: func() bool { st := node().Status; return st != nil && st.Workers != nil }, Then: func(*core.Scope) core.Node {
				return stat("host-workers", locales.PhHostWorkers, func(st protocol.DaemonStatus) int {
					if st.Workers == nil {
						return 0
					}
					return *st.Workers
				})
			}},
			stat("host-terminals", locales.PhHostTerminals, func(st protocol.DaemonStatus) int { return st.Terminals }),
		}}))
	}}
}

// hostBelow keeps card apart from the one above it.
func hostBelow(card core.Node) core.Node {
	return core.View{Style: core.Style{Margin: core.Edges{Top: 12}}, Children: []core.Node{card}}
}

// hostFact is a row of a card that only tells something, laid out as a phone.ActionRow.
type hostFact struct {
	TestID      string
	Icon        phone.Icon
	Text, Value func() string
}

// Edge is where the row's text starts.
func (f hostFact) Edge() core.Points { return phone.LabelEdge }

func (f hostFact) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	// Text and value share a line, and large text or a long language puts the value under it.
	line := []core.Node{phone.Label(f.Text, phone.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 0)}
	if f.Value != nil {
		line = append(line, core.Show{When: func() bool { return f.Value() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(f.Value, phone.TypeBody.Merge(core.Style{FontVariant: core.FontTabularNums, FlexShrink: core.Shrink(1)}), colors.Muted, 0)
		}})
	}
	return core.View{TestID: f.TestID, Role: core.RoleText, LabelFunc: func() string { return phone.Spoken(f.Text(), phone.Told(f.Value)) },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(8, phone.Inset)},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(21), FlexShrink: core.NoShrink}, Children: []core.Node{theme.IconOf(f.Icon, 21, colors.Muted)}},
			core.View{Style: phone.Grow, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignBaseline, Gap: 10}, Children: line}}},
		}}
}
