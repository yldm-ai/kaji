package workspace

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
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// compactionCard is the timeline row of a compaction: a divider naming what happened to the context, with the tokens before and after and how long it took, and the instructions or the failure below it. The divider opens what the agent wrote down to go on from.
func compactionCard(cx *core.Scope, app *state.AppState, sessionID func() string, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	detail := func() protocol.CompactionDetail {
		if c := itemFn().Item.Compaction; c != nil {
			return *c
		}
		return protocol.CompactionDetail{Trigger: protocol.CompactionManual}
	}
	failed := func() bool { d := detail(); return d.Error != "" && !itemFn().Item.Streaming }
	tone := func() core.Color {
		if failed() {
			return theme.StatusDanger(cx.Dark())
		}
		return colors.Muted()
	}
	rule := func() core.Node {
		return core.View{
			Style:     core.Style{Height: core.Pt(1), FlexGrow: 1, FlexShrink: core.Shrink(1)},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} },
		}
	}
	note := func() string {
		d := detail()
		if failed() {
			return d.Error
		}
		if d.NeverReopens != "" {
			return locales.CompactionNeverReopens(cx)
		}
		if d.SessionLost {
			return locales.CompactionSessionLost(cx)
		}
		return d.Instructions
	}
	kept := KeptText(cx, app, sessionID, itemFn)
	said := []core.Node{
		theme.Icon(lucide.FoldVertical, 14, tone),
		core.Text{
			TestID:      "compaction-summary",
			ContentFunc: func() string { return CompactionSummary(cx, detail(), itemFn().Item.Streaming) },
			MaxLines:    1,
			Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
			StyleFunc:   func() core.Style { return core.Style{Color: tone()} },
		},
	}
	line := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	return core.View{
		TestID: "compaction-card",
		Style:  core.Style{Gap: 4, Padding: core.Symmetric(8, 8)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					rule(),
					core.Show{When: kept.Has, Then: func(cx *core.Scope) core.Node {
						return motion.Button{
							TestID:    "compaction-open",
							LabelFunc: func() string { return CompactionSummary(cx, detail(), false) },
							Expanded:  kept.Open,
							OnPress:   func(core.PressEvent) { kept.Toggle() },
							Style:     line.Merge(core.Style{Padding: core.Symmetric(3, 6), CornerRadius: 6}),
							StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} },
							Children:  append(slices.Clone(said), theme.IconOf(kept.Chevron, 13, colors.Muted)),
						}
					}, Else: func(cx *core.Scope) core.Node { return core.View{Style: line, Children: said} }},
					rule(),
				},
			},
			core.Show{
				When: func() bool { return note() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: note,
						MaxLines:    2,
						Style:       core.Style{FontSize: 11.5, AlignSelf: core.AlignCenter, TextAlign: core.TextAlignCenter},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					}
				},
			},
			core.Show{When: kept.Open, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "compaction-kept", Style: core.Style{Padding: core.Symmetric(4, 8)}, Children: []core.Node{
					reading.Text(cx, app, ui.TextView{MarkdownFunc: kept.Text, Selectable: true}),
				}}
			}},
		},
	}
}

// Kept is what an agent wrote down when it compacted, which a press on the row of the compaction opens and closes.
type Kept struct {
	Has, Open func() bool
	Text      func() string
	Toggle    func()
}

// KeptText is the Kept of a compaction's row. Whether it is open is remembered while the row is out of sight.
func KeptText(cx *core.Scope, app *state.AppState, sessionID func() string, row func() protocol.TimelineRow) Kept {
	k := Kept{Text: func() string {
		if c := row().Item.Compaction; c != nil {
			return c.Kept
		}
		return ""
	}}
	key := func() string {
		return app.ActiveHostID.Get() + "/" + sessionID() + "/r:" + strconv.FormatInt(row().Sequence, 10)
	}
	k.Has = core.NewMemo(cx, func() bool { return k.Text() != "" }).Get
	k.Open = core.NewMemo(cx, func() bool { return k.Has() && app.Chat.Disclosure.Get()[key()] }).Get
	k.Toggle = func() { setDisclosure(app, core.Untracked(cx, key), !core.Untracked(cx, k.Open)) }
	return k
}

// Chevron points down while the text is open.
func (k Kept) Chevron() *core.SVG {
	if k.Open() {
		return lucide.ChevronDown()
	}
	return lucide.ChevronRight()
}

// CompactionSummary is the compaction row's one line, e.g. "Auto-compacted · 118.0k → 9.0k tokens · 4s".
func CompactionSummary(cx *core.Scope, d protocol.CompactionDetail, streaming bool) string {
	switch {
	case d.Trigger == protocol.CompactionHandoff:
		return locales.CompactionHandoff(cx)
	case streaming:
		return locales.CompactionRunning(cx)
	case d.Canceled:
		return locales.CompactionCanceled(cx)
	case d.Error != "":
		return locales.CompactionFailed(cx)
	}
	parts := []string{locales.CompactionDone(cx)}
	switch d.Trigger {
	case protocol.CompactionAuto:
		parts[0] = locales.CompactionAuto(cx)
	case protocol.CompactionOverflow:
		parts[0] = locales.CompactionOverflow(cx)
	}
	switch {
	case d.BeforeTokens > 0 && d.AfterTokens > 0:
		parts = append(parts, locales.CompactionTokens(cx, CompactCount(d.BeforeTokens), CompactCount(d.AfterTokens)))
	case d.AfterTokens > 0:
		parts = append(parts, locales.CompactionTokensLeft(cx, CompactCount(d.AfterTokens)))
	}
	if d.DurationMs >= 1000 {
		parts = append(parts, FormatElapsed(time.Duration(d.DurationMs)*time.Millisecond))
	}
	return strings.Join(parts, " · ")
}
