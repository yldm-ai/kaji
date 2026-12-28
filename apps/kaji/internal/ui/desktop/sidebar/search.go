package sidebar

import (
	"slices"
	"strconv"
	"strings"
	"time"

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

func sessionResults(cx *core.Scope, app *state.AppState, only func() bool, hits func() []sessionHit, dismiss func()) core.Node {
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
				return motion.Button{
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
			}),
			core.Show{When: func() bool { return only() && len(hits()) > limit.Get() }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "sidebar-more-sessions", TextFunc: func() string { return locales.ShellShowMore(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { limit.Update(func(n int) int { return n + pageSize }) }}
			}},
		}}
	}}
}

type shortcutSession struct {
	id, title, workspace, bucket string
	updated                      time.Time
	qualify                      bool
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
		row := shortcutSession{id: s.ID, title: title, workspace: name, bucket: protocol.SessionStateBucket(*s), updated: s.UpdatedAt}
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

func sessionShortcuts(cx *core.Scope, app *state.AppState, sections func() []state.SidebarSection, searching func() bool, now func() time.Time, dismiss func()) core.Node {
	if !app.Workbench() {
		return core.Group{}
	}
	return core.Show{When: func() bool { return !searching() && !app.ShowArchived.Get() }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		rows := core.NewMemoFunc(cx, func() []shortcutSession {
			// Keep the targets still while the user walks the list. A new host or filter still invalidates the set of eligible workspaces.
			app.ActiveHostID.Get()
			if app.Shell.SidebarFrozen.Get() != nil {
				return shortcutSessions(sections(), app.Sessions.GetUntracked())
			}
			return shortcutSessions(sections(), app.Sessions.Get())
		}, slices.Equal)
		group := func(key string, title func(*core.Scope) string, running bool) core.Node {
			collapsed := core.NewSignal(cx, false)
			limit := core.NewSignal(cx, 3)
			items := core.NewMemoFunc(cx, func() []shortcutSession {
				var out []shortcutSession
				for _, s := range rows.Get() {
					if (s.bucket == protocol.BucketRunning) == running {
						out = append(out, s)
					}
				}
				return out
			}, slices.Equal)
			label := func() string { return title(cx) }
			return core.Show{When: func() bool { return len(items.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 1, Padding: core.Edges{Top: 5, Bottom: 5}}, Children: []core.Node{
					motion.Button{TestID: "sidebar-" + key, LabelFunc: label, OnPress: func(core.PressEvent) { collapsed.Set(!collapsed.GetUntracked()); limit.Set(3) },
						Style:     core.Style{Direction: core.Row, Gap: 5, Height: core.Pt(25), AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 7), CornerRadius: 6},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
						Children: []core.Node{
							theme.Textf(label, 11.5, ui.Semibold, colors.Muted),
							theme.Textf(func() string { return strconv.Itoa(len(items.Get())) }, 11, ui.Medium, colors.Faint),
							core.View{Style: core.Style{FlexGrow: 1}},
							core.Icon{SVGFunc: func() *core.SVG {
								if collapsed.Get() {
									return lucide.ChevronRight()
								}
								return lucide.ChevronDown()
							}, Style: core.Style{Width: core.Pt(12), Height: core.Pt(12)}, StyleFunc: theme.Colored(colors.Muted)},
						}},
					core.Show{When: func() bool { return !collapsed.Get() }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							core.Each(func() []shortcutSession { list := items.Get(); return list[:min(limit.Get(), len(list))] }, func(row shortcutSession) string { return row.id }, func(cx *core.Scope, item func() shortcutSession, _ func() int) core.Node {
								return shortcutRow(cx, app, item, now, dismiss)
							}),
							core.Show{When: func() bool { return len(items.Get()) > limit.Get() }, Then: func(cx *core.Scope) core.Node {
								return motion.Button{TestID: "sidebar-" + key + "-more", LabelFunc: func() string { return locales.ShellShowMore(cx) }, OnPress: func(core.PressEvent) { limit.Set(limit.GetUntracked() + 8) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 20), Gap: 5}, Children: []core.Node{theme.Icon(lucide.Plus, 11, colors.Muted), theme.Textf(func() string { return locales.ShellShowMore(cx) }, 12, ui.Regular, colors.Muted)}}
							}},
						}
					}},
				}}
			}}
		}
		return core.Group{group("running", locales.SessionStatusRunning, true), group("recent", locales.PaletteRecent, false)}
	}}
}

func shortcutRow(cx *core.Scope, app *state.AppState, item func() shortcutSession, now func() time.Time, dismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	id := item().id
	active := func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedSessionID.Get() == id }
	name := func() string { return protocol.WorkspaceSessionTitle(item().workspace, item().title) }
	return motion.Button{TestID: "sidebar-quick-" + id, LabelFunc: name, Tooltip: core.Text{ContentFunc: name}, Selected: active,
		OnPress: func(core.PressEvent) {
			if session := app.Session(id); session == nil || session.Archived {
				return
			}
			if app.OpenSession(id) && dismiss != nil {
				dismiss()
			}
		},
		Style: core.Style{Height: core.Pt(30), Direction: core.Row, Gap: 7, AlignItems: core.AlignCenter, CornerRadius: 7, Padding: core.Symmetric(0, 8)},
		StyleFunc: func() core.Style {
			if active() {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{Hover: &core.Style{Background: colors.Hover()}}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				return core.Style{Background: theme.StateBucketDot(item().bucket, cx.Dark(), colors.Faint())}
			}},
			core.Text{ContentFunc: func() string { return item().caption() }, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
			core.Text{ContentFunc: func() string {
				if item().bucket == protocol.BucketRunning || item().updated.IsZero() {
					return ""
				}
				return shellkit.ShortDuration(max(0, now().Sub(item().updated)))
			}, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(colors.Muted)},
		}}
}
