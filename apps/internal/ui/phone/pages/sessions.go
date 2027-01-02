package pages

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionsPage is the mounted list of every session of every computer.
type sessionsPage struct {
	cx        *core.Scope
	app       *state.AppState
	colors    phone.Colors
	list      *state.SessionList
	clock     *core.Signal[time.Time]
	filter    *core.Signal[state.SessionCategory]
	rows      *core.Memo[[]sessionRow]
	workspace func() *protocol.Workspace // nil for the fleet
	// all is whether the list opens on every session, as that of a workspace does and the one beside the tabs.
	all bool
	// last is what the page showed and under which filter. It keeps its order while touched or scrolled, and sort has it put in order again.
	last              []sessionRow
	lastFilter        state.SessionCategory
	touched, scrolled bool
	sort              *core.Signal[int]
}

// sessionRow is a session in its place in the list.
type sessionRow struct {
	state.SessionEntry
	// Group is the category the row stands under. While the list is held it stays the one the session had, so that no row moves, and the row itself says what the session does now.
	Group state.SessionCategory
	// First marks the row that has the name of the group over it.
	First bool
}

// PhoneSessions shows the history of one workspace, or of the fleet when workspace is empty. The fleet starts with the sessions that run or need the user, a history with all.
func PhoneSessions(cx *core.Scope, app *state.AppState, workspace string) core.Node {
	return phoneSessions(cx, app, workspace, false)
}

// PhoneLanding is what stands beside the tabs until a page is opened: every session of every computer, and the key that starts a new one. It keeps a filter of its own, as the tabs open the page of the fleet with theirs.
func PhoneLanding(cx *core.Scope, app *state.AppState) core.Node {
	return phoneSessions(cx, app, "", true)
}

func phoneSessions(cx *core.Scope, app *state.AppState, workspace string, landing bool) core.Node {
	shown := navigation.PhoneSessions
	if landing {
		shown = ""
	}
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		p := &sessionsPage{cx: cx, app: app, colors: phone.ColorsOf(cx), clock: usageview.MinuteClock(cx), filter: navigation.Of(app.Shell).SessionsFilter, sort: core.NewSignal(cx, 0), all: workspace != "" || landing}
		if p.all {
			p.filter = core.NewSignal(cx, state.SessionsAll)
		}
		// The page stays mounted under the conversation it opens.
		p.list = state.NewWorkspaceSessionList(cx, app, workspace, func() bool {
			return navigation.Of(app.Shell).PhoneTop().Page == shown && cx.Env().Lifecycle() != core.LifecycleBackground
		})
		title := func() string { return locales.PhSessionsAll(cx) }
		var trailing core.Node
		if workspace != "" {
			p.workspace = core.NewMemo(cx, func() *protocol.Workspace {
				list := app.Workspaces.Get()
				for i := range list {
					if list[i].ID == workspace {
						return &list[i]
					}
				}
				return nil
			}).Get
			title = func() string {
				if w := p.workspace(); w != nil {
					if s := app.Session(app.WorkspaceSessionID(workspace)); s != nil {
						return cmp.Or(state.WorkTitle(*w, s.Title), w.Branch, w.ID)
					}
					return cmp.Or(w.Title, w.Branch, w.ID)
				}
				return locales.PhWorkSessions(cx)
			}
			trailing = phone.IconButton{TestID: "workspace-files", Icon: lucide.FolderOpen, Tint: p.colors.Text,
				Label:    func() string { return locales.PaneFiles(cx) },
				Disabled: func() bool { return !phone.Online(app) || p.workspace() == nil || p.workspace().Archived },
				OnPress:  func() { app.OpenWorkspacePane(workspace, state.PaneEditor) },
			}
		}
		p.rows = core.NewMemoFunc(cx, p.build, slices.Equal[[]sessionRow])
		id, back, offline := "sessions-page", phone.Back(cx, app), phone.OfflineBar(cx, app)
		if landing {
			// The tabs beside it say that the computer is offline.
			id, back, offline = "sessions-landing", nil, nil
			trailing = phone.IconButton{TestID: "landing-compose", Icon: lucide.SquarePen, Tint: p.colors.Text,
				Label:    func() string { return locales.PhoneNewConversation(cx) },
				Disabled: func() bool { return !phone.Online(app) },
				OnPress:  func() { navigation.Of(app.Shell).OpenCompose(navigation.ComposeTarget{}) },
			}
		}
		return core.View{TestID: id, Style: phone.Fill, Children: []core.Node{
			phone.PageHeader(cx, title, back, trailing),
			offline,
			p.chips(cx),
			p.body(cx),
		}}
	})
}

// sessionGroupCount is how many ranks sessionGroupRank gives, one for each of state.SessionGroups.
const sessionGroupCount = 6

func sessionGroupRank(g state.SessionCategory) int {
	switch g {
	case state.SessionsRunning:
		return 0
	case state.SessionsNeedsInput:
		return 1
	case state.SessionsBlocked:
		return 2
	case state.SessionsDone:
		return 3
	case state.SessionsFailed:
		return 4
	case state.SessionsArchived:
		return 5
	}
	return slices.Index(state.SessionGroups, g)
}

type sessionRowKey struct {
	serverID string
	id       string
}

// build is what the filter leaves (tracked), by category and there the one that changed last first, or in the order it had while the list is held. Under a finger no row leaves: one that the filter no longer has stays until the finger is up.
func (p *sessionsPage) build() []sessionRow {
	p.sort.Get()
	filter := p.filter.Get()
	entries := p.list.Entries.Get()
	holding := filter == p.lastFilter && (p.touched || p.scrolled) && len(p.last) > 0
	var next []sessionRow
	if !holding {
		// Fast path (not held): counting scatter by sessionGroupRank in O(N), zero maps and zero key allocations.
		var counts [sessionGroupCount]int
		total := 0
		for i := range entries {
			if entries[i].In(filter) {
				counts[sessionGroupRank(entries[i].Category())]++
				total++
			}
		}
		if total > 0 {
			next = make([]sessionRow, total)
			var off [sessionGroupCount]int
			sum := 0
			for g := range counts {
				off[g] = sum
				sum += counts[g]
			}
			for i := range entries {
				e := &entries[i]
				if !e.In(filter) {
					continue
				}
				grp := e.Category()
				r := sessionGroupRank(grp)
				next[off[r]] = sessionRow{SessionEntry: *e, Group: grp}
				off[r]++
			}
		}
	} else {
		type heldKey struct {
			idx   int
			rank  int
			group int
		}
		fallback := len(p.last)
		at := make(map[sessionRowKey]int, len(p.last))
		for i := range p.last {
			e := &p.last[i]
			at[sessionRowKey{serverID: e.ServerID, id: e.ID}] = i
		}
		raw := make([]sessionRow, 0, max(len(entries), len(p.last)))
		keys := make([]heldKey, 0, max(len(entries), len(p.last)))
		var there map[sessionRowKey]bool
		if p.touched {
			there = make(map[sessionRowKey]bool, len(entries))
		}
		for i := range entries {
			e := &entries[i]
			k := sessionRowKey{serverID: e.ServerID, id: e.ID}
			pos, shown := at[k]
			if e.In(filter) || shown && p.touched {
				grp := e.Category()
				rank := fallback
				if shown {
					rank = pos
					grp = p.last[pos].Group
				}
				keys = append(keys, heldKey{idx: len(raw), rank: rank, group: sessionGroupRank(grp)})
				raw = append(raw, sessionRow{SessionEntry: *e, Group: grp})
				if there != nil {
					there[k] = true
				}
			}
		}
		if p.touched {
			for i := range p.last {
				was := &p.last[i]
				if !there[sessionRowKey{serverID: was.ServerID, id: was.ID}] {
					keys = append(keys, heldKey{idx: len(raw), rank: i, group: sessionGroupRank(was.Group)})
					raw = append(raw, *was)
				}
			}
		}
		if len(keys) > 1 {
			slices.SortStableFunc(keys, func(a, b heldKey) int {
				if a.rank != b.rank {
					return cmp.Compare(a.rank, b.rank)
				}
				return cmp.Compare(a.group, b.group)
			})
			// Apply permutation in-place via cycle decomposition so we reuse raw without a second allocation.
			for i := range keys {
				if keys[i].idx < 0 || keys[i].idx == i {
					keys[i].idx = -1
					continue
				}
				tmp := raw[i]
				dst := i
				for {
					src := keys[dst].idx
					keys[dst].idx = -1
					if src == i {
						raw[dst] = tmp
						break
					}
					raw[dst] = raw[src]
					dst = src
				}
			}
		}
		next = raw
	}
	// A workspace with only one group already says the state on each row.
	grouped := filter == state.SessionsActive || filter == state.SessionsAll
	if grouped && p.workspace != nil {
		grouped = slices.ContainsFunc(next, func(r sessionRow) bool { return r.Group != next[0].Group })
	}
	for i := range next {
		next[i].First = grouped && (i == 0 || next[i].Group != next[i-1].Group)
	}
	p.last, p.lastFilter = next, filter
	return next
}

// sessionCategoryNames are what the chips and the groups of the list are called.
var sessionCategoryNames = map[state.SessionCategory]func(*core.Scope) string{
	state.SessionsActive: locales.PhSessionsActive, state.SessionsAll: locales.PhControlAll, state.SessionsRunning: locales.PhControlRunning, state.SessionsNeedsInput: locales.PhSessionsNeedsInput, state.SessionsBlocked: locales.TaskBoardBlocked,
	state.SessionsDone: locales.PhSessionsDone, state.SessionsFailed: locales.PhControlFailed, state.SessionsArchived: locales.PhSpaceArchived,
}

func (p *sessionsPage) chips(cx *core.Scope) core.Node {
	categories := state.SessionCategories
	if p.all {
		// Keep what the list opens on in view even on a narrow phone.
		categories = slices.Concat([]state.SessionCategory{state.SessionsAll, state.SessionsActive}, state.SessionGroups)
	}
	options := core.NewMemoFunc(cx, func() []phone.Chip {
		counts := state.CountSessions(p.list.Entries.Get())
		var out []phone.Chip
		for _, c := range categories {
			// Keep a selected category when the last row changes status, so the user can still return to All.
			if p.workspace != nil && c != state.SessionsAll && c != p.filter.Get() {
				if counts[c] == 0 {
					continue
				}
				// Active only narrows the list when it combines several groups and leaves another out.
				if c == state.SessionsActive && (counts[c] == max(counts[state.SessionsRunning], counts[state.SessionsNeedsInput], counts[state.SessionsBlocked]) || counts[c] == counts[state.SessionsAll]) {
					continue
				}
			}
			out = append(out, phone.Chip{ID: string(c), Text: sessionCategoryNames[c](cx), Count: counts[c], Waits: c == state.SessionsNeedsInput})
		}
		return out
	}, slices.Equal[[]phone.Chip])
	return core.Show{When: func() bool {
		return p.workspace == nil || len(options.Get()) > 2 || p.filter.Get() != state.SessionsAll
	}, Then: func(cx *core.Scope) core.Node {
		return phone.Chips(cx, "sessions-chips", options.Get, func() string { return string(p.filter.Get()) }, func(id string) { p.filter.Set(state.SessionCategory(id)) })
	}}
}

func (p *sessionsPage) empty(cx *core.Scope) core.Node {
	history := func() bool {
		return p.workspace != nil && p.filter.Get() == state.SessionsAll && len(p.list.Missing()) == 0
	}
	text := func() string {
		if history() {
			return locales.SessionsEmpty(cx)
		}
		return locales.PhControlNothing(cx)
	}
	start := core.Show{When: func() bool {
		if !history() || !phone.Online(p.app) {
			return false
		}
		w := p.workspace()
		return w != nil && !w.Archived
	}, Then: func(cx *core.Scope) core.Node {
		return phone.Button{TestID: "sessions-start", Kind: phone.Primary, Text: func() string { return locales.PhWorkNewSession(cx) }, OnPress: func() {
			if w := core.Untracked(cx, p.workspace); w != nil && !w.Archived {
				p.app.OpenWorkspacePane(w.ID, state.PaneChat)
				p.app.StartNewSessionDraft()
			}
		}}
	}}
	return core.View{TestID: "sessions-nothing", Children: []core.Node{phone.EmptyList(cx, lucide.ListTree, text, start)}}
}

func (p *sessionsPage) body(cx *core.Scope) core.Node {
	scroll, refreshing := &core.Ref{}, core.NewSignal(cx, false)
	release := func() {
		if !p.touched && !p.scrolled {
			p.sort.Update(func(n int) int { return n + 1 })
		}
	}
	hand := phone.NewListHold(cx, func(held bool) {
		p.touched = held
		if !held {
			// Also further down the list, where the order stays: what left meanwhile goes now.
			p.sort.Update(func(n int) int { return n + 1 })
		}
	})
	first := true
	cx.Effect(func() {
		p.filter.Get()
		if !first {
			cx.Untrack(func() { scroll.ScrollTo(core.Point{}, false) })
		}
		first = false
	})
	missing := func() string { return strings.Join(p.list.Missing(), ", ") }
	key := func(r sessionRow) string { return r.Key() }
	list := phone.Column("sessions-list",
		core.Show{When: func() bool { return missing() != "" }, Then: func(cx *core.Scope) core.Node {
			note := phone.Label(func() string { return locales.PhSessionsMissing(cx, missing()) }, phone.TypeMeta.Merge(core.Style{Padding: core.Symmetric(8, phone.Inset)}), p.colors.Waiting, 0)
			note.TestID = "sessions-missing"
			return note
		}},
		core.Show{When: func() bool { return len(p.rows.Get()) == 0 }, Then: p.empty},
		core.List{
			// The archive can hold thousands, so only the rows in view are built.
			Viewport: core.ListViewportParent, MaxCells: 12, EstimatedSize: 90,
			Count: func() int { return len(p.rows.Get()) },
			Key:   func(i int) any { return key(p.rows.Get()[i]) },
			RowType: func(i int) any {
				rows := p.rows.Get()
				return i >= 0 && i < len(rows) && rows[i].First
			},
			Row: func(cx *core.Scope, r core.ListRow) core.Node {
				item := core.NewMemo(cx, func() sessionRow {
					if rows, i := p.rows.Get(), r.Index(); i >= 0 && i < len(rows) {
						return rows[i]
					}
					return sessionRow{}
				}).Get
				row := p.row(cx, func() state.SessionEntry { return item().SessionEntry })
				if isFirst, _ := r.Type().(bool); isFirst {
					return core.Group{
						core.View{
							TestIDFunc: func() string { return "sessions-group-" + string(item().Group) },
							Children: []core.Node{phone.SheetTitle(cx, func() string {
								if fn := sessionCategoryNames[item().Group]; fn != nil {
									return fn(cx)
								}
								return ""
							})},
						},
						row,
					}
				}
				return row
			},
		},
	)
	list.Ref = scroll
	list.OnScroll = func(e core.ScrollEvent) {
		if was := p.scrolled; was != (e.Offset.Y > 8) {
			p.scrolled = !was
			release()
		}
	}
	list = hand.Scrolls(phone.KeepOffset(cx, list))
	p.scrolled = list.ContentOffset.Y > 8
	list.Refreshing = refreshing.Get
	list.OnRefresh = func() {
		refreshing.Set(true)
		p.list.Refresh(func() { refreshing.Set(false) })
	}
	return core.View{Style: phone.Fill, OnTouchCapture: hand.OnTouch, Children: []core.Node{list}}
}

func (p *sessionsPage) row(cx *core.Scope, item func() state.SessionEntry) core.Node {
	id := func() string { return item().ID }
	return sessionLine{
		app: p.app, item: item, clock: p.clock, prefix: "sessions-row-", hostless: p.workspace != nil,
		open: func() bool { return p.list.Open(core.Untracked(cx, item)) },
		below: core.View{Style: core.Style{Direction: core.Row, Padding: core.Edges{Bottom: 9}}, Children: []core.Node{
			phone.MarkFunc(cx, func() string { return "sessions-copy-" + id() }, func() string { return locales.PhSessionsCopy(cx, id()) }, nil, func() {
				cur := core.Untracked(cx, id)
				cx.SetClipboard(cur)
				cx.PlayHaptic(core.HapticLight)
				p.app.NotifyInfo(locales.PhSessionsCopied(cx))
			}, phone.Label(id, phone.TypeMonoName.Merge(core.Style{FlexShrink: core.Shrink(1)}), p.colors.Muted, 1), theme.Icon(lucide.Copy, 14, p.colors.Muted)),
		}},
	}.render(cx)
}

// sessionLine is one session of a list: what it is about, what it does and the computer it is on.
type sessionLine struct {
	app    *state.AppState
	item   func() state.SessionEntry
	clock  *core.Signal[time.Time]
	prefix string // of the test ID
	// hostless leaves out the computer while it answers, where the whole list is of one.
	hostless bool
	// grouped is for a row that always stands under the name of its category: it leads with the computer, whose dot says whether it answers, and says the state only where that is more than the category.
	grouped bool
	open    func() bool
	below   core.Node
}

func (l sessionLine) says(cx *core.Scope) string {
	e := l.item()
	s := sessionStateText(cx, e.State)
	if l.grouped {
		host := e.HostName
		if e.Offline {
			host += " · " + locales.HomeHostOffline(cx)
		}
		if s == sessionCategoryNames[e.Category()](cx) {
			return host
		}
		return host + " · " + s
	}
	if e.Offline {
		return s + " · " + e.HostName + " · " + locales.HomeHostOffline(cx)
	}
	if l.hostless {
		return s
	}
	return s + " · " + e.HostName
}

func (l sessionLine) render(cx *core.Scope) core.Node {
	colors, item := phone.ColorsOf(cx), l.item
	title := func() string {
		e := item()
		return cmp.Or(e.Title, e.ID)
	}
	when := func() string { return controlWhen(cx, item().Updated, l.clock.Get()) }
	says := func() string { return l.says(cx) }
	provider := func() string { return item().Provider }
	row := phone.Row{
		TestIDFunc: func() string { return l.prefix + item().ID },
		LabelFunc:  func() string { return phone.Spoken(title(), says(), when()) },
		Avatar:     phone.TileAvatar{Project: func() string { return item().ServerID }, Provider: provider, Extends: func() string { return l.app.ProviderExtends(provider()) }},
		Title:      title,
		TitleLines: 2,
		Place:      when,
		Detail:     says,
		DetailTint: func() core.Color {
			e := item()
			switch c := e.Category(); {
			case e.Offline:
				// What an offline computer last said must not look like what happens now.
				return colors.Faint()
			case c == state.SessionsRunning:
				return colors.Up()
			case e.NeedsSomebody():
				return colors.Waiting()
			case c == state.SessionsFailed:
				return colors.Danger()
			}
			return colors.Muted()
		},
		Below: l.below,
		OnPress: func() {
			if !l.open() {
				l.app.NotifyInfo(locales.PhSessionsAway(cx))
			}
		},
	}
	if l.grouped {
		row.DetailTint = func() core.Color {
			if e := item(); !e.Offline && e.NeedsSomebody() {
				return colors.Waiting()
			}
			return colors.Muted()
		}
		row.Lead = core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink, Margin: core.Edges{Right: -4}}, StyleFunc: theme.Filled(func() core.Color {
			if item().Offline {
				return colors.Disabled()
			}
			return colors.Up()
		})}
	}
	// Each row is alone in its cell of the list, where a Hairline takes itself for the last one and hides.
	return core.View{Children: []core.Node{row, core.View{Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Left: phone.TextEdge}}, StyleFunc: theme.Filled(colors.Line)}}}
}

// sessionStateText says what a session in state does, more closely than its category.
func sessionStateText(cx *core.Scope, s string) string {
	switch s {
	case protocol.HookStateNeedsInput:
		return locales.PhSessionsAsks(cx)
	case protocol.HookStateBlocked:
		return locales.TaskBoardBlocked(cx)
	case protocol.HookStateWaitingInput:
		return locales.PhSessionsForYou(cx)
	case protocol.HookStateWaiting:
		return locales.PhSessionsWaiting(cx)
	case protocol.HookStateWaitingReset:
		return locales.PhSessionsWaitingReset(cx)
	case protocol.HookStateFailed:
		return locales.PhControlFailed(cx)
	case protocol.HookStateDone:
		return locales.PhSessionsDone(cx)
	case protocol.HookStateClosed:
		return locales.SessionStatusClosed(cx)
	case protocol.HookStateArchived:
		return locales.PhSpaceArchived(cx)
	}
	return locales.PhControlRunning(cx)
}
