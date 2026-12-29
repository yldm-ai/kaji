package spaces

import (
	"strconv"

	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	mobilepages "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile/pages"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneSpaces is the Spaces tab.
func PhoneSpaces(cx *core.Scope, app *state.AppState) core.Node {
	return phone.TabPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "spaces-surface", Style: phone.Fill, Children: []core.Node{PhoneView(cx, app)}}
	})
}

// phoneArrange is how the list is laid out: what groups it, the label it is narrowed to, its order, what a row shows and which workspaces it leaves out. A choice between groupings or labels closes the sheet, as its answer is the list under it; the switches do not.
func phoneArrange(cx *core.Scope, app *state.AppState, open *core.Signal[bool], choose func(), show func(string)) core.Node {
	sh := app.Shell
	colors := phone.ColorsOf(cx)
	closed := func() { open.Set(false) }
	pick := func(id string, text func() string, lead core.Node, on func() bool, run func()) core.Node {
		return phone.ActionRow{TestID: id, Text: text, Leading: lead, Checked: on, OnPress: func() { run(); closed() }}
	}
	group := func(mode, id string, icon phone.Icon, text func() string) core.Node {
		return pick(id, text, theme.IconOf(icon, 21, colors.Muted), func() bool { return sh.GroupingNow() == mode }, func() {
			_ = sh.SidebarGrouping.Set(mode)
			_ = sh.SidebarProjectHint.Set(false)
		})
	}
	toggle := func(id string, text func() string, on func() bool, flip func()) core.Node {
		flips := &core.Ref{}
		return core.View{LabelFor: flips, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(3, phone.Inset)}, Children: []core.Node{
			phone.Label(text, phone.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 0),
			phone.Switch{Ref: flips, TestID: id, Label: text, Checked: on, OnChange: func(bool) { flip() }},
		}}
	}
	saved := func(p *core.Persisted[bool]) func() { return func() { _ = p.Set(!p.GetUntracked()) } }
	origin := func(name, id string, text func() string) core.Node {
		return toggle(id, text, func() bool { return sh.ProvenanceHidden(name) }, func() { sh.ToggleProvenanceFilter(name) })
	}
	destination := func(id string, icon phone.Icon, text func(*core.Scope) string, count func() int) core.Node {
		return phone.ActionRow{TestID: "spaces-view-" + id, Icon: icon, Text: func() string { return text(cx) }, Push: true,
			Value: func() string {
				if n := count(); n > 0 {
					return strconv.Itoa(n)
				}
				return ""
			},
			OnPress: func() { closed(); show(id) },
		}
	}
	return phone.Sheet{TestID: "spaces-arrange", Open: open.Get, OnClose: closed, Title: func() string { return locales.NavSpaces(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Bottom: 12}}, Children: []core.Node{
			core.Show{When: func() bool { return !app.ShowArchived.Get() }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					phone.Card(cx, "",
						destination(spacesBoard, lucide.Kanban, locales.PhSpaceBoard, func() int { return mobilepages.PhoneBoardCount(app) }),
						destination(spacesCompare, lucide.GitCompare, locales.PhSpaceCompare, func() int { return mobilepages.PhoneArenaCount(app) }),
						destination(spacesArchived, lucide.Archive, locales.PhSpaceArchived, func() int {
							n := 0
							for _, w := range app.Workspaces.Get() {
								if w.Archived {
									n++
								}
							}
							return n
						}),
					),
					phone.CardTitle(cx, func() string { return locales.PhSpaceArrange(cx) }),
					phone.Card(cx, "",
						group(state.SidebarGroupProject, "sidebar-group-project", lucide.FolderGit2, func() string { return locales.ShellGroupByProject(cx) }),
						group(state.SidebarGroupStatus, "sidebar-group-status", lucide.ListChecks, func() string { return locales.ShellGroupByStatus(cx) }),
						group(state.SidebarGroupTimeline, "sidebar-group-timeline", lucide.CalendarDays, func() string { return locales.ShellGroupByTime(cx) }),
						group(state.SidebarGroupTopic, "sidebar-group-topic", lucide.Shapes, func() string { return locales.ShellGroupByTopic(cx) }),
					),
				}
			}},
			core.Show{When: func() bool { return !app.ShowArchived.Get() && sh.GroupingNow() == state.SidebarGroupTopic }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.Show{When: app.Topics.MaySwitch, Then: func(cx *core.Scope) core.Node {
						return phoneSwitches(cx, toggle("sidebar-topics-automatic", func() string { return locales.TopicAutomatic(cx) }, app.Topics.On, func() { app.Topics.SetOn(cx, !core.Untracked(cx, app.Topics.On)) }))
					}},
					phone.Card(cx, "", phone.ActionRow{TestID: "sidebar-topics-again", Icon: lucide.Sparkles, Text: func() string { return locales.TopicSortAgain(cx) }, Disabled: func() bool { return !app.Topics.On() || app.Topics.Sorting() || !phone.Online(app) }, OnPress: func() { closed(); app.Topics.Sort(true) }}),
				}
			}},
			core.View{Children: []core.Node{
				phone.CardTitle(cx, func() string { return locales.LabelsTitle(cx) }),
				phone.Card(cx, "sidebar-labels",
					pick("sidebar-label-all", func() string { return locales.SidebarAllLabels(cx) }, theme.Icon(lucide.Tag, 21, colors.Muted), func() bool { return app.SelectedLabelID.Get() == "" }, func() { app.SelectedLabelID.Set("") }),
					core.Each(app.Labels.Get, func(l protocol.WorkspaceLabel) string { return l.ID }, func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
						id := item().ID
						return pick("sidebar-label-"+id, func() string { return item().Name }, phone.Swatch(func() core.Color { return theme.IdentityFill(item().Color) }), func() bool { return app.SelectedLabelID.Get() == id }, func() { app.SelectedLabelID.Set(id) })
					}),
					phone.ActionRow{TestID: "sidebar-manage-labels", Icon: lucide.Pencil, Text: func() string { return locales.SidebarManageLabels(cx) }, Push: true, OnPress: func() { closed(); app.LabelManagerOpen.Set(true) }},
				),
			}},
			core.View{Children: []core.Node{
				phone.CardTitle(cx, func() string { return locales.SidebarDisplay(cx) }),
				phoneSwitches(cx,
					core.Show{When: func() bool { return sh.GroupingNow() == state.SidebarGroupProject && !app.ShowArchived.Get() }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							toggle("sidebar-active-first", func() string { return locales.SidebarActiveFirst(cx) }, app.SidebarActiveFirst.Get, func() { app.SidebarActiveFirst.Update(func(v bool) bool { return !v }) }),
							phone.Hairline(cx, phone.Inset),
							toggle("sidebar-nested", func() string { return locales.SidebarNested(cx) }, sh.SidebarNested.Get, saved(sh.SidebarNested)),
							phone.Hairline(cx, phone.Inset),
						}
					}},
					toggle("sidebar-show-branch", func() string { return locales.SidebarShowBranch(cx) }, sh.SidebarShowBranch.Get, saved(sh.SidebarShowBranch)),
					phone.Hairline(cx, phone.Inset),
					toggle("sidebar-show-source", func() string { return locales.SidebarShowSource(cx) }, sh.SidebarShowSource.Get, saved(sh.SidebarShowSource)),
				),
			}},
			core.Show{When: func() bool { return !app.ShowArchived.Get() }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
					phoneSwitches(cx,
						origin(state.SidebarHideAutomation, "sidebar-hide-automation", func() string { return locales.SidebarHideAutomation(cx) }),
						phone.Hairline(cx, phone.Inset),
						origin(state.SidebarHideCLI, "sidebar-hide-cli", func() string { return locales.SidebarHideCLI(cx) }),
						phone.Hairline(cx, phone.Inset),
						origin(state.SidebarHideOtherClient, "sidebar-hide-other-client", func() string { return locales.SidebarHideOtherClient(cx) }),
					),
					core.Show{When: func() bool { return sh.GroupingNow() == state.SidebarGroupProject }, Then: func(cx *core.Scope) core.Node {
						return phone.Card(cx, "", phone.ActionRow{TestID: "sidebar-fold-projects", Icon: lucide.ListChevronsDownUp, Text: func() string {
							if sh.ProjectsFolded() {
								return locales.SidebarExpandProjects(cx)
							}
							return locales.SidebarCollapseProjects(cx)
						}, OnPress: func() { closed(); sh.FoldProjects(!core.Untracked(cx, sh.ProjectsFolded)) }})
					}},
					core.Show{When: sh.AnyUnread, Then: func(cx *core.Scope) core.Node {
						return phone.Card(cx, "", phone.ActionRow{TestID: "spaces-read-all", Icon: lucide.CheckCheck, Text: func() string { return locales.WorkspaceMarkAllRead(cx) }, OnPress: func() { closed(); sh.MarkAllRead() }})
					}},
					phone.Card(cx, "", phone.ActionRow{TestID: "spaces-select", Icon: lucide.CircleCheck, Text: func() string { return locales.PhSpaceSelect(cx) }, Disabled: func() bool {
						return !slices.ContainsFunc(app.Workspaces.Get(), func(w protocol.Workspace) bool { return !w.Archived })
					}, OnPress: func() { closed(); choose() }}),
				}}
			}},
		}},
	}}
}

// phoneSwitches is a card of switches, whose rows have no icon and so keep to the text's edge with their hairlines.
func phoneSwitches(cx *core.Scope, rows ...core.Node) core.Node {
	return core.View{Style: core.Style{Margin: core.Symmetric(0, phone.Inset), Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(phone.ColorsOf(cx).Surface), Children: rows}
}
