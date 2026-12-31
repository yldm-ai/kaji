package sidebar

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type sessionHit struct {
	id, title, workspace, excerpt string
	updated                       time.Time
}

type shortcutSortKey struct {
	idx  int
	sec  int64
	nsec int32
}

type shortcutSessionsScratch struct {
	names map[string]string
	first map[string]int
	rows  []shortcutSession
	keys  []shortcutSortKey
}

var shortcutSessionsPool = sync.Pool{
	New: func() any {
		return &shortcutSessionsScratch{
			names: make(map[string]string, 128),
			first: make(map[string]int, 256),
		}
	},
}

type matchingSessionsScratch struct {
	workspaces map[string]string
	hits       []sessionHit
	keys       []shortcutSortKey
}

var matchingSessionsPool = sync.Pool{
	New: func() any {
		return &matchingSessionsScratch{
			workspaces: make(map[string]string, 128),
		}
	},
}

// Start from the filtered sections so a session cannot reveal a workspace hidden by a label or source filter.
func matchingSessions(query string, sections []state.SidebarSection, sessions []protocol.SessionSnapshot) []sessionHit {
	matcher := state.NewSearchMatcher(query)
	if matcher.Empty() || len(sections) == 0 || len(sessions) == 0 {
		return nil
	}
	sc := matchingSessionsPool.Get().(*matchingSessionsScratch)
	defer func() {
		clear(sc.workspaces)
		clear(sc.hits)
		sc.hits = sc.hits[:0]
		sc.keys = sc.keys[:0]
		matchingSessionsPool.Put(sc)
	}()
	workspaces := sc.workspaces
	for i := range sections {
		ws := sections[i].Workspaces
		for j := range ws {
			workspaces[ws[j].ID] = ws[j].Title
		}
	}
	if len(workspaces) == 0 {
		return nil
	}
	var terms []string
	var termsLoaded bool
	getTerms := func() []string {
		if !termsLoaded {
			terms = state.SearchTerms(query)
			termsLoaded = true
		}
		return terms
	}
	hits := sc.hits[:0]
	keys := sc.keys[:0]
	for i := range sessions {
		s := &sessions[i]
		if s.Archived {
			continue
		}
		workspace, visible := workspaces[s.WorkspaceID]
		if !visible {
			continue
		}
		matched, field := matcher.MatchSessionDetail(s)
		if !matched {
			continue
		}
		title := strings.TrimSpace(s.Title)
		derived := false
		if title == "" {
			title = protocol.DeriveSessionTitle(s.LastUserText)
			derived = true
		}
		hit := sessionHit{id: s.ID, title: title, workspace: workspace, updated: s.UpdatedAt}
		switch {
		case field == 1 && !derived:
			// Single-term matched the non-empty title directly: no excerpt needed.
		case field == 2 && !derived:
			// Single-term did not match Title, matched LastUserText.
			hit.excerpt = protocol.SearchSnippet(s.LastUserText, getTerms(), 56)
		case field == 3 && !derived:
			// Single-term did not match Title or LastUserText, matched LastAssistantText.
			hit.excerpt = protocol.SearchSnippet(s.LastAssistantText, getTerms(), 56)
		default:
			if !matcher.Matches1(title) {
				if matcher.Matches1(s.LastUserText) {
					hit.excerpt = protocol.SearchSnippet(s.LastUserText, getTerms(), 56)
				} else if matcher.Matches1(s.LastAssistantText) {
					hit.excerpt = protocol.SearchSnippet(s.LastAssistantText, getTerms(), 56)
				}
			}
		}
		idx := len(hits)
		hits = append(hits, hit)
		t := s.UpdatedAt
		keys = append(keys, shortcutSortKey{idx: idx, sec: t.Unix(), nsec: int32(t.Nanosecond())})
	}
	sc.hits = hits
	sc.keys = keys
	if len(hits) == 0 {
		return nil
	}
	if len(keys) > 1 {
		slices.SortStableFunc(keys, func(a, b shortcutSortKey) int {
			if a.sec != b.sec {
				if b.sec < a.sec {
					return -1
				}
				return 1
			}
			if a.nsec != b.nsec {
				if b.nsec < a.nsec {
					return -1
				}
				return 1
			}
			return 0
		})
	}
	out := make([]sessionHit, len(keys))
	for i, k := range keys {
		out[i] = hits[k.idx]
	}
	return out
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
		rest := func(on bool) { app.Shell.FreezeSidebar(state.FreezeResults, on) }
		cx.Cleanup(func() { rest(false) })
		return core.View{OnMouseEnter: func(core.MouseEvent) { rest(true) }, OnMouseLeave: func(core.MouseEvent) { rest(false) }, Style: core.Style{Padding: core.Symmetric(4, 8), Gap: 2}, Children: []core.Node{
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
	if len(sections) == 0 || len(sessions) == 0 {
		return nil
	}
	sc := shortcutSessionsPool.Get().(*shortcutSessionsScratch)
	defer func() {
		clear(sc.names)
		clear(sc.first)
		clear(sc.rows)
		sc.rows = sc.rows[:0]
		sc.keys = sc.keys[:0]
		shortcutSessionsPool.Put(sc)
	}()

	names := sc.names
	for i := range sections {
		ws := sections[i].Workspaces
		for j := range ws {
			names[ws[j].ID] = ws[j].Title
		}
	}
	if len(names) == 0 {
		return nil
	}
	first := sc.first
	rows := sc.rows[:0]
	keys := sc.keys[:0]
	for i := range sessions {
		s := &sessions[i]
		if s.Archived || s.SideChatOf != "" || s.ParentSessionID != "" {
			continue
		}
		name, ok := names[s.WorkspaceID]
		if !ok {
			continue
		}
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = protocol.DeriveSessionTitle(s.LastUserText)
		}
		if title == "" {
			continue
		}
		idx := len(rows)
		bucket := protocol.SessionStateBucket(*s)
		row := shortcutSession{id: s.ID, title: title, workspace: name, workspaceID: s.WorkspaceID, bucket: bucket, place: bucket, updated: s.UpdatedAt}
		if prev, seen := first[title]; !seen {
			first[title] = idx
		} else if rows[prev].workspace != name {
			rows[prev].qualify = true
		}
		rows = append(rows, row)
		t := s.UpdatedAt
		keys = append(keys, shortcutSortKey{idx: idx, sec: t.Unix(), nsec: int32(t.Nanosecond())})
	}
	sc.rows = rows
	sc.keys = keys
	if len(rows) == 0 {
		return nil
	}
	// The first row of a title knows by now whether the title is in several workspaces, which goes for all of its rows.
	for i := range rows {
		rows[i].qualify = rows[first[rows[i].title]].qualify
	}
	// Sort compact 16-byte timestamp keys instead of swapping 112-byte shortcutSession structs.
	if len(keys) > 1 {
		slices.SortStableFunc(keys, func(a, b shortcutSortKey) int {
			if a.sec != b.sec {
				if b.sec < a.sec {
					return -1
				}
				return 1
			}
			if a.nsec != b.nsec {
				if b.nsec < a.nsec {
					return -1
				}
				return 1
			}
			return 0
		})
	}
	out := make([]shortcutSession, len(keys))
	for i, k := range keys {
		out[i] = rows[k.idx]
	}
	return out
}

const (
	shortcutGroupAttention = iota
	shortcutGroupPinned
	shortcutGroupRunning
	shortcutGroupRecent
	shortcutGroupCount
)

func shortcutGroupSlot(bucket string, pinned bool) int {
	switch {
	case bucket == protocol.BucketNeedsInput || bucket == protocol.BucketFailed:
		return shortcutGroupAttention
	case pinned:
		return shortcutGroupPinned
	case bucket == protocol.BucketRunning:
		return shortcutGroupRunning
	default:
		return shortcutGroupRecent
	}
}

func groupShortcutSessions(all []shortcutSession, pinned map[string]bool) [shortcutGroupCount][]shortcutSession {
	var out [shortcutGroupCount][]shortcutSession
	if len(all) == 0 {
		return out
	}
	var counts [shortcutGroupCount]int
	for i := range all {
		counts[shortcutGroupSlot(all[i].place, pinned[all[i].id])]++
	}
	slab := make([]shortcutSession, len(all))
	off := 0
	for slot, n := range counts {
		if n > 0 {
			out[slot] = slab[off : off : off+n]
			off += n
		}
	}
	for i := range all {
		slot := shortcutGroupSlot(all[i].place, pinned[all[i].id])
		out[slot] = append(out[slot], all[i])
	}
	return out
}

// holdRows gives the rows of fresh the order they have in held, as state.FreezeLayout does for workspaces: they show their fresh data, those that are gone leave, and new ones wait. place carries over what a row keeps from the time it was held.
func holdRows[T any](fresh, held []T, key func(T) string, place func(now, was T) T) []T {
	byKey := make(map[string]T, len(fresh))
	for _, r := range fresh {
		byKey[key(r)] = r
	}
	out := make([]T, 0, len(held))
	for _, was := range held {
		if now, ok := byKey[key(was)]; ok {
			out = append(out, place(now, was))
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
			list := pins.Get()
			if len(list) == 0 {
				return nil
			}
			ids := make(map[string]bool, len(list))
			for _, pin := range list {
				if pin.Host == host {
					ids[pin.Session] = true
				}
			}
			return ids
		}, maps.Equal)
		// Partition shortcut sessions across all four buckets in a single pass with one flat backing slab.
		grouped := core.NewMemoFunc(cx, func() [shortcutGroupCount][]shortcutSession {
			return groupShortcutSessions(rows(), pinned.Get())
		}, equalShortcutGroups)
		group := func(slot int, key string, title func(*core.Scope) string) core.Node {
			collapsed := func() bool { return app.Shell.SectionCollapsed("sessions:" + key) }
			limit := core.NewSignal(cx, 3)
			items := core.NewMemoFunc(cx, func() []shortcutSession {
				return grouped.Get()[slot]
			}, equalShortcutSessions)
			label := func() string { return title(cx) }
			return core.Show{When: func() bool { return len(items.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
				folds := &core.Ref{}
				motion.Fold(cx, folds, func() bool { return !collapsed() })
				return core.View{Ref: folds, Style: core.Style{Gap: 1, Padding: core.Edges{Top: 5, Bottom: 5}}, Children: []core.Node{
					motion.Button{TestID: "sidebar-" + key, LabelFunc: label, Expanded: func() bool { return !collapsed() }, OnPress: func(core.PressEvent) { app.Shell.ToggleSection("sessions:" + key); limit.Set(3) },
						Style:     core.Style{Direction: core.Row, Gap: 5, Height: core.Pt(25), AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 7), CornerRadius: 6},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
						Children: []core.Node{
							theme.IconOf(func() *core.SVG {
								if collapsed() {
									return lucide.ChevronRight()
								}
								return lucide.ChevronDown()
							}, 12, colors.Faint),
							theme.Textf(label, 12, ui.Medium, colors.Muted),
							theme.Textf(func() string { return strconv.Itoa(len(items.Get())) }, 11, ui.Medium, colors.Faint),
						}},
					core.Show{When: func() bool { return !collapsed() }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							core.EachFunc(func() []shortcutSession { list := items.Get(); return list[:min(limit.Get(), len(list))] }, func(row shortcutSession) string { return row.id }, equalShortcutSession, func(cx *core.Scope, item func() shortcutSession, _ func() int) core.Node {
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
			group(shortcutGroupAttention, "attention", locales.SessionStatusAttention),
			group(shortcutGroupPinned, "pinned", locales.ShellPinned),
			group(shortcutGroupRunning, "running", locales.SessionStatusRunning),
			group(shortcutGroupRecent, "recent", locales.PaletteRecent),
		}
	}}
}

// A host can reuse another host's session IDs. Keep pins local to this desktop and that host.
type sessionPin struct{ Host, Session string }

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
		// The whole line lights up under the pointer, with its own corners.
		Style: core.Style{Height: core.Pt(30), FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Direction: core.Row, Gap: 7, AlignItems: core.AlignCenter, Padding: core.Edges{Left: 8}, Hover: &core.Style{}},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
				return core.Style{Background: theme.StateBucketDot(item().bucket, cx.Dark(), colors.Faint())}
			}},
			// The workspace owns the selection fill. Its session stays recognizable even in the shortcuts above it.
			core.Text{ContentFunc: func() string { return item().caption() }, MaxLines: 1, Style: core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
				if active() {
					ink := colors.Accent()
					if theme.Contrast(ink, theme.SidebarSurface(cx)) < 4.5 {
						ink = colors.Text()
					}
					return core.Style{Color: ink, FontWeight: ui.Semibold}
				}
				return core.Style{Color: colors.Text()}
			}},
		}}
	body := core.View{
		Style:        core.Style{Direction: core.Row, Height: core.Pt(30), AlignItems: core.AlignCenter, CornerRadius: 7, Padding: core.Edges{Right: 4}},
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		StyleFunc: func() core.Style {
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
						return shellkit.ShortDuration(max(0, app.HostTime(now()).Sub(item().updated)))
					}, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(colors.Muted)}
				}},
			}},
		},
	}
	return ui.ContextMenu{Trigger: body, Children: sessionActions(cx, app, pins, id)}
}
