package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// selection is the bar under the columns while tasks are picked: one text for all of them, and what can be done with them. Under it stand the tasks that the host refused.
func (p *tasksPage) selection(cx *core.Scope) core.Node {
	b, s := p.board, p.board.Selection
	note := func() string { return locales.TaskBoardSelectionNote(cx) }
	idle := func(n func() []protocol.TaskRecord) func() bool {
		return func() bool { return s.Busy() || len(n()) == 0 }
	}
	return core.View{TestID: "task-selection", Style: core.Style{Gap: 6, Padding: core.Symmetric(8, 10), CornerRadius: 10, BorderWidth: 1, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{Background: p.colors.Surface(), BorderColor: p.colors.Line()}
	}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8}, Children: []core.Node{
			core.Text{TestID: "task-selection-count", Role: core.RoleStatus, LiveRegion: core.LiveRegionPolite, ContentFunc: func() string {
				if s.Busy() {
					return locales.TaskBoardProgress(cx, s.Done.Get(), s.Total.Get())
				}
				return locales.ShellSelectedCount(cx, len(b.PickedTasks()))
			}, Style: core.Style{FontSize: 12.5, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Text)},
			motion.Input{TestID: "task-selection-note", Value: s.Note.Get, OnChange: func(text string) { s.Note.Set(text); s.Failed.Set("") }, LabelFunc: note, PlaceholderFunc: note, Disabled: s.Busy, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(220), MinWidth: core.Pt(160), Height: core.Pt(28)}},
			motion.Select[string]{TestID: "task-selection-move", LabelFunc: func() string { return locales.TaskBoardMoveTo(cx) }, Value: func() string { return "" }, Disabled: idle(b.PickedTasks), OnChange: func(column string) {
				if column != "" {
					b.MovePicked(column)
				}
			}, OptionsFunc: func() []ui.Option[string] {
				out := []ui.Option[string]{{Label: locales.TaskBoardMoveTo(cx)}}
				for _, c := range []string{protocol.TaskColumnBacklog, protocol.TaskColumnToDo, protocol.TaskColumnDoing, protocol.TaskColumnReview, protocol.TaskColumnNone} {
					out = append(out, ui.Option[string]{Value: c, Label: state.TaskColumnLabel(cx, c)})
				}
				return out
			}},
			motion.Action{TestID: "task-selection-reject", TextFunc: func() string { return locales.TaskBoardRejectCount(cx, len(b.Rejectable())) }, Icon: lucide.RotateCcw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, Disabled: idle(b.Rejectable), OnPress: b.RejectPicked},
			motion.Action{TestID: "task-selection-accept", TextFunc: func() string { return locales.TaskBoardAcceptCount(cx, len(b.Acceptable())) }, Icon: lucide.Check, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: idle(b.Acceptable), OnPress: b.AcceptPicked},
			motion.IconButton{TestID: "task-selection-end", Icon: lucide.X, Size: 28, IconSize: 15, LabelFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { b.Select(false) }},
		}},
		core.Show{When: func() bool { return s.Failed.Get() != "" }, Then: func(*core.Scope) core.Node {
			return p.fault("task-selection-failed", s.Failed.Get, core.Style{})
		}},
		core.Show{When: func() bool { return len(s.Refused.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Scroll{TestID: "task-selection-refused", Style: core.Style{MaxHeight: core.Pt(120)}, Children: []core.Node{
				core.View{Style: core.Style{Gap: 3}, Children: []core.Node{
					core.Each(s.Refused.Get, func(r state.TaskRefusal) string { return r.Task.ID }, func(cx *core.Scope, item func() state.TaskRefusal, _ func() int) core.Node {
						return p.fault("task-refused-"+item().Task.ID, func() string { return state.TaskTitle(cx, item().Task) + ": " + item().Why }, core.Style{})
					}),
				}},
			}}
		}},
	}}
}
