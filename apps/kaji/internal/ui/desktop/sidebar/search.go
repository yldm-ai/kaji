package sidebar

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type sessionHit struct {
	id, title, workspace, excerpt string
	updated                       time.Time
}

// Start from the filtered sections so a session cannot reveal a workspace hidden by a label or source filter.
func matchingSessions(query string, sections []state.SidebarSection, sessions []protocol.SessionSnapshot) []sessionHit {
	matcher := state.NewSearchMatcher(query)
	if matcher.Empty() {
		return nil
	}
	workspaces := make(map[string]string)
	for _, section := range sections {
		for _, w := range section.Workspaces {
			workspaces[w.ID] = w.Title
		}
	}
	terms := state.SearchTerms(query)
	var hits []sessionHit
	for i := range sessions {
		s := &sessions[i]
		workspace, visible := workspaces[s.WorkspaceID]
		if !visible || s.Archived || !matcher.MatchesSession(s) {
			continue
		}
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = protocol.DeriveSessionTitle(s.LastUserText)
		}
		hit := sessionHit{id: s.ID, title: title, workspace: workspace, updated: s.UpdatedAt}
		if !matcher.Matches(title) {
			for _, text := range []string{s.LastUserText, s.LastAssistantText} {
				if matcher.Matches(text) {
					hit.excerpt = protocol.SearchSnippet(text, terms, 56)
					break
				}
			}
		}
		hits = append(hits, hit)
	}
	slices.SortStableFunc(hits, func(a, b sessionHit) int { return b.updated.Compare(a.updated) })
	return hits
}

func searchScopes(cx *core.Scope, app *state.AppState, only *core.Signal[bool], hits func() []sessionHit) core.Node {
	colors := ui.ColorsOf(cx)
	tab := func(id string, sessions bool, label func() string) core.Node {
		selected := func() bool { return only.Get() == sessions }
		return motion.Button{
			TestID: "sidebar-scope-" + id, LabelFunc: label, Selected: selected,
			OnPress: func(core.PressEvent) { only.Set(sessions) },
			Style:   core.Style{Height: core.Pt(28), CornerRadius: 14, Padding: core.Symmetric(0, 10), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: colors.Now().Selection, Color: colors.Accent()}
				}
				return core.Style{Color: colors.Muted(), Hover: &core.Style{Background: colors.Hover(), Color: colors.Text()}}
			},
			Children: []core.Node{core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold}}},
		}
	}
	global := func() string { return locales.SearchChatsTitle(cx) }
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(4, 10), FlexShrink: core.NoShrink}, Children: []core.Node{
		tab("all", false, func() string { return locales.SearchScopeAll(cx) }),
		tab("sessions", true, func() string { return locales.SettingsGroupSessions(cx) + "  " + strconv.Itoa(len(hits())) }),
		core.View{Style: core.Style{FlexGrow: 1}},
		ui.Tooltip{TextFunc: global, Trigger: motion.IconButton{TestID: "sidebar-search-chats", Icon: lucide.TextSearch, LabelFunc: global, Size: 28, IconSize: 16, OnPress: func() {
			app.SearchChats(app.SidebarFilter.GetUntracked())
			app.ChatSearchOpen.Set(true)
		}}},
	}}
}

func sessionResults(cx *core.Scope, app *state.AppState, pins *core.Persisted[[]sessionPin], only func() bool, hits func() []sessionHit, dismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	const pageSize = 50
	limit := core.NewSignal(cx, pageSize)
	cx.Effect(func() {
		app.SidebarFilter.Get()
		limit.Set(pageSize)
	})
	rows := func() []sessionHit {
		all := hits()
		if !only() {
			return all[:min(len(all), 3)]
		}
		return all[:min(len(all), limit.Get())]
	}
	return core.Show{When: func() bool { return len(hits()) > 0 }, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: only, Then: func(cx *core.Scope) core.Node { return emptyList(cx, app) }}
	}, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Padding: core.Symmetric(4, 8), Gap: 2}, Children: []core.Node{
			core.Each(rows, func(h sessionHit) string { return h.id }, func(cx *core.Scope, item func() sessionHit, _ func() int) core.Node {
				id := item().id
				selected := func() bool { return app.SelectedSessionID.Get() == id }
				label := func() string { return protocol.WorkspaceSessionTitle(item().workspace, item().title) }
				row := motion.Button{
					TestID: "sidebar-hit-" + id, LabelFunc: label, Selected: selected, Tooltip: core.Text{ContentFunc: label},
					OnPress: func(core.PressEvent) {
						if app.OpenSession(id) && dismiss != nil {
							dismiss()
						}
					},
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(7, 8), CornerRadius: 8},
					StyleFunc: func() core.Style {
						if selected() {
							return core.Style{Background: colors.Now().Selection}
						}
						return core.Style{Hover: &core.Style{Background: colors.Hover()}}
					},
					Children: []core.Node{
						theme.Icon(lucide.MessageSquareText, 15, colors.Accent),
						core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
							core.Text{ContentFunc: func() string { return item().title }, MaxLines: 2, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
							core.Show{When: func() bool { return item().excerpt != "" }, Then: func(cx *core.Scope) core.Node {
								return core.Text{ContentFunc: func() string { return item().excerpt }, MaxLines: 2, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text)}
							}},
							core.Text{ContentFunc: func() string { return item().workspace }, MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Muted)},
						}},
					},
				}
				return ui.ContextMenu{Trigger: row, Children: sessionActions(cx, app, pins, id)}
			}),
			core.Show{When: func() bool { return only() && len(hits()) > limit.Get() }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "sidebar-more-sessions", TextFunc: func() string { return locales.ShellShowMore(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { limit.Update(func(n int) int { return n + pageSize }) }}
			}},
		}}
	}}
}

type shortcutSession struct {
	id, title, workspace, workspaceID, bucket string
	// place is the state whose group holds the row, which is the one it had when the sidebar was frozen.
	place   string
	updated time.Time
	qualify bool
}

func (s shortcutSession) caption() string {
	if s.qualify {
		return protocol.WorkspaceSessionTitle(s.workspace, s.title)
	}
	return s.title
}

// Derive both groups from the visible workspaces so project, label and source filters also apply to shortcuts.
func shortcutSessions(sections []state.SidebarSection, sessions []protocol.SessionSnapshot) []shortcutSession {
	names := make(map[string]string)
	for _, sec := range sections {
		for _, w := range sec.Workspaces {
			names[w.ID] = w.Title
		}
	}
	var rows []shortcutSession
	first := make(map[string]int)
	for i := range sessions {
		s := &sessions[i]
		name, ok := names[s.WorkspaceID]
		if !ok || s.Archived || s.SideChatOf != "" || s.ParentSessionID != "" {
			continue
		}
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = protocol.DeriveSessionTitle(s.LastUserText)
		}
		if title == "" {
			continue
		}
		bucket := protocol.SessionStateBucket(*s)
		row := shortcutSession{id: s.ID, title: title, workspace: name, workspaceID: s.WorkspaceID, bucket: bucket, place: bucket, updated: s.UpdatedAt}
		if index, ok := first[title]; !ok {
			first[title] = len(rows)
		} else if rows[index].qualify || rows[index].workspace != name {
			rows[index].qualify = true
			row.qualify = true
		}
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b shortcutSession) int { return b.updated.Compare(a.updated) })
	return rows
}

// holdShortcuts gives the rows of fresh the order and the groups they have in held, as state.FreezeLayout does for workspaces: they show their fresh data, those that are gone leave, and new ones wait.
func holdShortcuts(fresh, held []shortcutSession) []shortcutSession {
	byID := make(map[string]shortcutSession, len(fresh))
	for _, s := range fresh {
		byID[s.id] = s
	}
	out := make([]shortcutSession, 0, len(held))
	for _, was := range held {
		if s, ok := byID[was.id]; ok {
			s.place = was.place
			out = append(out, s)
		}
	}
	return out
}

func sessionShortcuts(cx *core.Scope, app *state.AppState, pins *core.Persisted[[]sessionPin], rows func() []shortcutSession, searching func() bool, now func() time.Time, dismiss func()) core.Node {
	if !app.Workbench() {
		return core.Group{}
	}
	return core.Show{When: func() bool {
		return !searching() && !app.ShowArchived.Get() && !app.Shell.SectionCollapsed("sessions:all")
	}, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		pinned := core.NewMemoFunc(cx, func() map[string]bool {
			host := app.ActiveHostID.Get()
			ids := make(map[string]bool)
			for _, pin := range pins.Get() {
				if pin.Host == host {
					ids[pin.Session] = true
				}
			}
			return ids
		}, maps.Equal)
		group := func(key string, title func(*core.Scope) string, icon func() *core.SVG) core.Node {
			collapsed := func() bool { return app.Shell.SectionCollapsed("sessions:" + key) }
			limit := core.NewSignal(cx, 3)
			items := core.NewMemoFunc(cx, func() []shortcutSession {
				var out []shortcutSession
				ids := pinned.Get()
				for _, s := range rows() {
					if shortcutGroup(s.place, ids[s.id]) == key {
						out = append(out, s)
					}
				}
				return out
			}, slices.Equal)
			label := func() string { return title(cx) }
			return core.Show{When: func() bool { return len(items.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 1, Padding: core.Edges{Top: 5, Bottom: 5}}, Children: []core.Node{
					motion.Button{TestID: "sidebar-" + key, LabelFunc: label, Expanded: func() bool { return !collapsed() }, OnPress: func(core.PressEvent) { app.Shell.ToggleSection("sessions:" + key); limit.Set(3) },
						Style:     core.Style{Direction: core.Row, Gap: 5, Height: core.Pt(25), AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 7), CornerRadius: 6},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
						Children: []core.Node{
							theme.Icon(icon, 13, colors.Muted), theme.Textf(label, 11.5, ui.Semibold, colors.Muted),
							theme.Textf(func() string { return strconv.Itoa(len(items.Get())) }, 11, ui.Medium, colors.Faint),
							core.View{Style: core.Style{FlexGrow: 1}},
							core.Icon{SVGFunc: func() *core.SVG {
								if collapsed() {
									return lucide.ChevronRight()
								}
								return lucide.ChevronDown()
							}, Style: core.Style{Width: core.Pt(12), Height: core.Pt(12)}, StyleFunc: theme.Colored(colors.Muted)},
						}},
					core.Show{When: func() bool { return !collapsed() }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							core.Each(func() []shortcutSession { list := items.Get(); return list[:min(limit.Get(), len(list))] }, func(row shortcutSession) string { return row.id }, func(cx *core.Scope, item func() shortcutSession, _ func() int) core.Node {
								return shortcutRow(cx, app, pins, item, now, dismiss, "sidebar-quick-", "sidebar-actions-")
							}),
							core.Show{When: func() bool { return len(items.Get()) > limit.Get() }, Then: func(cx *core.Scope) core.Node {
								label := func() string { return locales.HomeShowMore(cx, min(8, max(0, len(items.Get())-limit.Get()))) }
								return motion.Button{TestID: "sidebar-" + key + "-more", LabelFunc: label, OnPress: func(core.PressEvent) { limit.Set(limit.GetUntracked() + 8) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 20), Gap: 5}, Children: []core.Node{theme.Icon(lucide.Plus, 11, colors.Muted), theme.Textf(label, 12, ui.Regular, colors.Muted)}}
							}},
							core.Show{When: func() bool { return limit.Get() > 3 && len(items.Get()) > 3 }, Then: func(cx *core.Scope) core.Node {
								label := func() string { return locales.SidebarFewer(cx) }
								return motion.Button{TestID: "sidebar-" + key + "-less", LabelFunc: label, OnPress: func(core.PressEvent) { limit.Set(3) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 20), Gap: 5}, Children: []core.Node{theme.Icon(lucide.ChevronUp, 11, colors.Muted), theme.Textf(label, 12, ui.Regular, colors.Muted)}}
							}},
						}
					}},
				}}
			}}
		}
		return core.Group{
			group("attention", locales.SessionStatusAttention, lucide.Inbox),
			group("pinned", locales.ShellPinned, lucide.Pin),
			group("running", locales.SessionStatusRunning, lucide.Activity),
			group("recent", locales.PaletteRecent, lucide.Clock3),
		}
	}}
}

// A host can reuse another host's session IDs. Keep pins local to this desktop and that host.
type sessionPin struct{ Host, Session string }

// A request for input must surface even when a conversation is pinned.
func shortcutGroup(bucket string, pinned bool) string {
	switch {
	case bucket == protocol.BucketNeedsInput || bucket == protocol.BucketFailed:
		return "attention"
	case pinned:
		return "pinned"
	case bucket == protocol.BucketRunning:
		return "running"
	default:
		return "recent"
	}
}

func sessionActions(cx *core.Scope, app *state.AppState, pins *core.Persisted[[]sessionPin], id string) []core.Node {
	pin := func() sessionPin { return sessionPin{app.ActiveHostID.Get(), id} }
	pinned := func() bool { return slices.Contains(pins.Get(), pin()) }
	return []core.Node{
		core.Show{When: func() bool {
			s := app.Session(id)
			return s != nil && s.ParentSessionID == "" && s.SideChatOf == "" && !s.Archived
		}, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{TestID: "sidebar-pin-" + id, Icon: lucide.Pin, TextFunc: func() string {
				if pinned() {
					return locales.ActionUnpin(cx)
				}
				return locales.ActionPin(cx)
			}, OnSelect: func() {
				key := core.Untracked(cx, pin)
				_ = pins.Update(func(list []sessionPin) []sessionPin {
					if i := slices.Index(list, key); i >= 0 {
						return slices.Delete(slices.Clone(list), i, i+1)
					}
					return append(slices.Clone(list), key)
				})
			}}
		}},
		core.Show{When: func() bool {
			return !app.SinglePane.Get() && app.SelectedWorkspaceID.Get() != "" && app.CanOpenSessionSplit(id)
		}, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{TestID: "sidebar-split-" + id, Icon: lucide.Columns2, TextFunc: func() string { return locales.SessionSplitOpen(cx) }, OnSelect: func() { app.OpenSessionSplit(id) }}
		}},
		motion.MenuItem{TestID: "sidebar-copy-link-" + id, Icon: lucide.Link, TextFunc: func() string { return locales.ComposerCopySessionLink(cx) }, OnSelect: func() { app.CopySessionLink(id) }},
		ui.MenuSeparator{},
		motion.MenuItem{TestID: "sidebar-archive-" + id, Icon: lucide.Archive, TextFunc: func() string { return locales.SessionArchive(cx) }, OnSelect: func() { app.ArchiveSession(id) }},
	}
}

func shortcutRow(cx *core.Scope, app *state.AppState, pins *core.Persisted[[]sessionPin], item func() shortcutSession, now func() time.Time, dismiss func(), rowID, menuID string) core.Node {
	colors := ui.ColorsOf(cx)
	id := item().id
	active := func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedSessionID.Get() == id }
	name := func() string { return protocol.WorkspaceSessionTitle(item().workspace, item().title) }
	hovered, open := core.NewSignal(cx, false), core.NewSignal(cx, false)
	row := motion.Button{TestID: rowID + id, LabelFunc: name, Tooltip: core.Text{ContentFunc: name}, Selected: active,
		OnPress: func(core.PressEvent) {
			if session := app.Session(id); session == nil || session.Archived {
				return
			}
			if app.OpenSession(id) && dismiss != nil {
				dismiss()
			}
		},
		Style: core.Style{Height: core.Pt(30), FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Direction: core.Row, Gap: 7, AlignItems: core.AlignCenter, Padding: core.Edges{Left: 8}},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				return core.Style{Background: theme.StateBucketDot(item().bucket, cx.Dark(), colors.Faint())}
			}},
			core.Text{ContentFunc: func() string { return item().caption() }, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
		}}
	body := core.View{
		Style:        core.Style{Direction: core.Row, Height: core.Pt(30), AlignItems: core.AlignCenter, CornerRadius: 7, Padding: core.Edges{Right: 4}},
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		StyleFunc: func() core.Style {
			if active() {
				return core.Style{Background: colors.Now().Selection}
			}
			if hovered.Get() || open.Get() {
				return core.Style{Background: colors.Hover()}
			}
			return core.Style{}
		},
		Children: []core.Node{
			row,
			core.View{Style: core.Style{Width: core.Pt(32), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter}, Children: []core.Node{
				core.Show{When: func() bool { return hovered.Get() || open.Get() || active() }, Then: func(cx *core.Scope) core.Node {
					return motion.Menu{
						TestID: menuID + id, LabelFunc: func() string { return locales.NavMore(cx) },
						Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
						Face:     motion.MenuFace{Style: core.Style{Height: core.Pt(24), Width: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(lucide.Ellipsis, 15, colors.Muted)}},
						Children: sessionActions(cx, app, pins, id),
					}
				}, Else: func(cx *core.Scope) core.Node {
					return core.Text{ContentFunc: func() string {
						if item().bucket == protocol.BucketRunning || item().updated.IsZero() {
							return ""
						}
						return shellkit.ShortDuration(max(0, now().Sub(item().updated)))
					}, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(colors.Muted)}
				}},
			}},
		},
	}
	return ui.ContextMenu{Trigger: body, Children: sessionActions(cx, app, pins, id)}
}
