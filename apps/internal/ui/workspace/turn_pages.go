package workspace

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewTurnPages follows the web pages a session opened in the turn that its reply item ended.
func NewTurnPages(cx *core.Scope, app *state.AppState, sessionID func() string, item func() protocol.TimelineRow) func() []string {
	var (
		cachedSession string
		cachedSeq     int64
		cachedApply   uint64
		cachedPageSeq uint64
		cachedPages   []string
		hasCached     bool
	)
	return core.NewMemoFunc(cx, func() []string {
		row := item()
		if row.Item.TurnDurationMs == 0 {
			hasCached = false
			cachedPages = nil
			return nil
		}
		id := sessionID()
		rows := app.TimelineSignal(id).Get()
		// O(1) fast path for streaming tail updates via applyStreamEvent that do not affect web-page tool calls.
		if hasCached && id == cachedSession && row.Sequence == cachedSeq {
			if applySeq, pageSeq, ok := app.TimelinePageCounter(id, rows); ok && applySeq != cachedApply && pageSeq == cachedPageSeq {
				cachedApply = applySeq
				return cachedPages
			}
		}
		pages := chatview.TurnPages(rows, row.Sequence)
		cachedSession = id
		cachedSeq = row.Sequence
		cachedPages = pages
		hasCached = true
		if applySeq, pageSeq, ok := app.TimelinePageCounter(id, rows); ok {
			cachedApply = applySeq
			cachedPageSeq = pageSeq
		} else {
			cachedApply = 0
			cachedPageSeq = 0
		}
		return pages
	}, slices.Equal[[]string]).Get
}

// turnPages is a line under a reply that says how many web pages the turn read, and opens the list of them. Each is a link that shows the address it leads to.
func turnPages(cx *core.Scope, app *state.AppState, pages func() []string) core.Node {
	return core.Show{When: func() bool { return len(pages()) > 0 }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		open := core.NewSignal(cx, false)
		pressed := func() core.Style {
			return core.Style{Hover: &core.Style{Background: colors.Hover()}, FocusVisible: &core.Style{Background: colors.Hover()}}
		}
		return core.View{Style: core.Style{Margin: core.Edges{Top: 6}, AlignItems: core.AlignStart, Gap: 2, MinWidth: core.Pt(0)}, Children: []core.Node{
			motion.Button{
				TestID:    "reply-pages",
				LabelFunc: func() string { return locales.ChatPagesRead(cx, len(pages())) },
				Expanded:  open.Get,
				OnPress:   func(core.PressEvent) { open.Set(!open.GetUntracked()) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(2, 6), CornerRadius: 6},
				StyleFunc: pressed,
				Children: []core.Node{
					theme.Icon(lucide.Globe, 12, colors.Muted),
					theme.Textf(func() string { return locales.ChatPagesRead(cx, len(pages())) }, 11, ui.Regular, colors.Muted),
					core.Show{When: open.Get, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.ChevronDown, 12, colors.Muted) }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 12, colors.Muted) }},
				},
			},
			motion.Reveal{When: open.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "reply-pages-list", Style: core.Style{MaxWidth: core.Pct(100), Padding: core.Edges{Left: 17}}, Children: []core.Node{
					core.Each(pages, func(p string) string { return p }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
						page := core.Untracked(cx, item)
						return motion.Button{
							TestID:    "reply-page",
							Label:     page,
							Role:      core.RoleLink,
							OnPress:   func(core.PressEvent) { app.OpenWebLink(page) },
							Style:     core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 6, MaxWidth: core.Pct(100)},
							StyleFunc: pressed,
							Children:  []core.Node{core.Text{Content: page, MaxLines: 3, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Accent)}},
						}
					}),
				}}
			}},
		}}
	}}
}
