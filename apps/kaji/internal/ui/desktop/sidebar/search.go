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
