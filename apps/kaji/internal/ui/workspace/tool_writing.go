package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// writingOf is how far the model is with the file the call of a row writes, zero when it writes none.
func writingOf(row protocol.TimelineRow) protocol.ToolWriting {
	if d := row.Item.Detail; d != nil && d.Writing != nil {
		return *d.Writing
	}
	return protocol.ToolWriting{}
}

// toolWritingCount counts the lines of a file while the model writes it.
func toolWritingCount(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	lines := core.NewMemo(cx, func() int { return writingOf(row()).Lines }).Get
	return core.Show{When: func() bool { return lines() > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Text{
			TestID:      "tool-writing-lines",
			ContentFunc: func() string { return "+" + strconv.Itoa(lines()) },
			MaxLines:    1,
			Style:       core.Style{FontSize: 12, FontFamily: ui.Mono},
			StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} },
		}
	}}
}

// toolWriting shows the last lines of a file while the model writes it.
func toolWriting(cx *core.Scope, app *state.AppState, row func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	tail := core.NewMemo(cx, func() string { return strings.TrimSuffix(writingOf(row()).Tail, "\n") }).Get
	lines := core.NewMemoFunc(cx, func() []string { return strings.Split(tail(), "\n") }, nil).Get
	return core.Show{When: func() bool { return tail() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{
			TestID: "tool-writing",
			Style:  core.Style{Borders: core.Edges{Top: 1}, Padding: core.Symmetric(8, 10)},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
			},
			Children: []core.Node{core.Each(func() []int {
				n := make([]int, len(lines()))
				for i := range n {
					n[i] = i
				}
				return n
			}, func(i int) int { return i }, func(cx *core.Scope, i func() int, _ func() int) core.Node {
				return core.Text{
					ContentFunc: func() string {
						if all := lines(); i() < len(all) {
							return all[i()]
						}
						return ""
					},
					MaxLines: 1,
					Style:    core.Style{FontFamily: app.CodeFamily(), LineHeight: toolDiffLine},
					StyleFunc: func() core.Style {
						return core.Style{Color: colors.Muted(), FontSize: app.CodeFontSize()}
					},
				}
			})},
		}
	}}
}
