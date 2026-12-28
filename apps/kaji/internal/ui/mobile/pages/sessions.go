package pages

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionsPage is the mounted list of every session of every computer.
type sessionsPage struct {
	cx     *core.Scope
	app    *state.AppState
	colors phone.Colors
	list   *state.SessionList
	clock  *core.Signal[time.Time]
	filter *core.Signal[state.SessionCategory]
	rows   *core.Memo[[]state.SessionEntry]
	// last is what the page showed and under which filter. It keeps its order while touched or scrolled, and sort has it put in order again.
	last              []state.SessionEntry
	lastFilter        state.SessionCategory
	touched, scrolled bool
	sort              *core.Signal[int]
}

// PhoneSessions shows the history of one workspace or the fleet when workspace is empty.
func PhoneSessions(cx *core.Scope, app *state.AppState, workspace string) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		p := &sessionsPage{cx: cx, app: app, colors: phone.ColorsOf(cx), clock: usageview.MinuteClock(cx), filter: core.NewSignal(cx, state.SessionsAll), sort: core.NewSignal(cx, 0)}
		// The page stays mounted under the conversation it opens.
		p.list = state.NewWorkspaceSessionList(cx, app, workspace, func() bool {
			return navigation.Of(app.Shell).PhoneTop().Page == navigation.PhoneSessions && cx.Env().Lifecycle() != core.LifecycleBackground
		})
		p.rows = core.NewMemoFunc(cx, p.build, slices.Equal[[]state.SessionEntry])
		title := func() string { return locales.PhSessionsAll(cx) }
		var files core.Node
		if workspace != "" {
			current := core.NewMemo(cx, func() *protocol.Workspace {
				list := app.Workspaces.Get()
				for i := range list {
					if list[i].ID == workspace {
						return &list[i]
					}
				}
				return nil
			}).Get
			title = func() string {
				if w := current(); w != nil {
					return cmp.Or(w.Title, w.Branch, w.ID)
				}
				return locales.PhWorkSessions(cx)
			}
			files = phone.IconButton{TestID: "workspace-files", Icon: lucide.FolderOpen, Tint: p.colors.Text,
				Label:    func() string { return locales.PaneFiles(cx) },
				Disabled: func() bool { return !phone.Online(app) || current() == nil || current().Archived },
				OnPress:  func() { app.OpenWorkspacePane(workspace, state.PaneEditor) },
			}
		}
		return core.View{TestID: "sessions-page", Style: phone.Fill, Children: []core.Node{
			phone.PageHeader(cx, title, phone.Back(cx, app), files),
			phone.OfflineBar(cx, app),
			p.chips(cx),
			p.body(cx),
		}}
	})
}

// build is what the filter leaves (tracked), in the order it had while the list is held.
func (p *sessionsPage) build() []state.SessionEntry {
	p.sort.Get()
	filter := p.filter.Get()
	next := slices.DeleteFunc(slices.Clone(p.list.Entries.Get()), func(e state.SessionEntry) bool { return !e.In(filter) })
	if filter == p.lastFilter && (p.touched || p.scrolled) {
		at := make(map[string]int, len(p.last))
		for i, e := range p.last {
			at[e.Key()] = i
		}
		rank := func(e state.SessionEntry) int {
			if i, ok := at[e.Key()]; ok {
				return i
			}
			return len(p.last)
		}
		slices.SortStableFunc(next, func(a, b state.SessionEntry) int { return cmp.Compare(rank(a), rank(b)) })
	}
	p.last, p.lastFilter = next, filter
	return next
}

func (p *sessionsPage) chips(cx *core.Scope) core.Node {
	names := map[state.SessionCategory]func(*core.Scope) string{
		state.SessionsAll: locales.PhControlAll, state.SessionsRunning: locales.PhControlRunning, state.SessionsNeedsInput: locales.PhSessionsNeedsInput,
		state.SessionsDone: locales.PhSessionsDone, state.SessionsFailed: locales.PhControlFailed, state.SessionsArchived: locales.PhSpaceArchived,
	}
	return phone.Chips(cx, "sessions-chips", func() []phone.Chip {
		counts := state.CountSessions(p.list.Entries.Get())
		var out []phone.Chip
		for _, c := range state.SessionCategories {
			out = append(out, phone.Chip{ID: string(c), Text: names[c](cx), Count: counts[c], Waits: c == state.SessionsNeedsInput})
		}
		return out
	}, func() string { return string(p.filter.Get()) }, func(id string) { p.filter.Set(state.SessionCategory(id)) })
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
		release()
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
	key := func(e state.SessionEntry) string { return e.Key() }
	list := phone.Column("sessions-list",
		core.Show{When: func() bool { return missing() != "" }, Then: func(cx *core.Scope) core.Node {
			note := phone.Label(func() string { return locales.PhSessionsMissing(cx, missing()) }, phone.TypeMeta.Merge(core.Style{Padding: core.Symmetric(8, phone.Inset)}), p.colors.Waiting, 0)
			note.TestID = "sessions-missing"
			return note
		}},
		core.Show{When: func() bool { return len(p.rows.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "sessions-nothing", Children: []core.Node{phone.EmptyList(cx, lucide.ListTree, func() string { return locales.PhControlNothing(cx) })}}
		}},
		core.List{
			// The archive can hold thousands, so only the rows in view are built.
			Viewport: core.ListViewportParent, MaxCells: 12, EstimatedSize: 90,
			Count: func() int { return len(p.rows.Get()) },
			Key:   func(i int) any { return key(p.rows.Get()[i]) },
			Row: func(cx *core.Scope, r core.ListRow) core.Node {
				return core.Each(func() []state.SessionEntry {
					if rows, i := p.rows.Get(), r.Index(); i < len(rows) {
						return rows[i : i+1]
					}
					return nil
				}, key, func(cx *core.Scope, item func() state.SessionEntry, _ func() int) core.Node { return p.row(cx, item) })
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
	built := core.Untracked(cx, item)
	id, colors := built.ID, p.colors
	title := func() string { return cmp.Or(item().Title, id) }
	when := func() string { return controlWhen(cx, item().Updated, p.clock.Get()) }
	says := func() string {
		e := item()
		parts := []string{sessionStateText(cx, e.State), e.HostName}
		if e.Offline {
			parts = append(parts, locales.HomeHostOffline(cx))
		}
		return strings.Join(parts, " · ")
	}
	provider := func() string { return item().Provider }
	row := phone.Row{
		TestID:    "sessions-row-" + id,
		LabelFunc: func() string { return phone.Spoken(title(), says(), when()) },
		Avatar:    phone.TileAvatar{Project: func() string { return item().ServerID }, Provider: provider, Extends: func() string { return p.app.ProviderExtends(provider()) }},
		Title:     title,
		Place:     when,
		Detail:    says,
		DetailTint: func() core.Color {
			e := item()
			switch c := state.CategoryOf(e.State); {
			case e.Offline:
				// What an offline computer last said must not look like what happens now.
				return colors.Faint()
			case c == state.SessionsRunning:
				return colors.Up()
			case c == state.SessionsNeedsInput:
				return colors.Waiting()
			case c == state.SessionsFailed:
				return colors.Danger()
			}
			return colors.Muted()
		},
		Below: core.View{Style: core.Style{Direction: core.Row, Padding: core.Edges{Bottom: 9}}, Children: []core.Node{
			phone.Mark(cx, "sessions-copy-"+id, func() string { return locales.PhSessionsCopy(cx, id) }, nil, func() {
				cx.SetClipboard(id)
				cx.PlayHaptic(core.HapticLight)
				p.app.NotifyInfo(locales.PhSessionsCopied(cx))
			}, phone.Label(func() string { return id }, phone.TypeMonoName.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Muted, 1), theme.Icon(lucide.Copy, 14, colors.Muted)),
		}},
		OnPress: func() {
			if !p.list.Open(core.Untracked(cx, item)) {
				p.app.NotifyInfo(locales.PhSessionsAway(cx))
			}
		},
	}
	// Each row is alone in its cell of the list, where a Hairline takes itself for the last one and hides.
	return core.View{Children: []core.Node{row, core.View{Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Left: phone.TextEdge}}, StyleFunc: theme.Filled(colors.Line)}}}
}

// sessionStateText says what a session in state does, more closely than its category.
func sessionStateText(cx *core.Scope, s string) string {
	switch s {
	case protocol.HookStateNeedsInput:
		return locales.PhSessionsAsks(cx)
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
