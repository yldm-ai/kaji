package review

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SubagentTranscriptSheet is a sub-agent's own timeline on a phone, in the type of the conversation it works for.
func SubagentTranscriptSheet(cx *core.Scope, app *state.AppState) core.Node {
	colors, viewer := phone.ColorsOf(cx), app.SubagentViewer()
	// The transcript stays while the sheet slides out, so its height does not change under it.
	shown := core.NewSignalFunc(cx, state.SubagentRef{}, nil)
	cx.Effect(func() {
		if ref := viewer.Get(); ref.SubagentID != "" {
			shown.Set(ref)
		}
	})
	subagent := func() protocol.ProviderSubagent { s, _ := reviewdata.SubagentAt(app, shown.Get()); return s }
	// It gives way to the page of a step and is back after it.
	open := func() bool {
		return viewer.Get().SubagentID != "" && navigation.Of(app.Shell).PhoneTop().Page == navigation.PhoneThread
	}
	back := core.Show{When: func() bool { _, ok := reviewdata.OuterSubagent(app, shown.Get()); return ok }, Then: func(cx *core.Scope) core.Node {
		return phone.IconButton{TestID: "subagent-transcript-back", Icon: lucide.CornerUpLeft, Label: func() string { return locales.ShellBack(cx) }, OnPress: func() {
			if outer, ok := reviewdata.OuterSubagent(app, shown.GetUntracked()); ok {
				app.OpenSubagentTranscript(outer.ParentSessionID, outer.SubagentID)
			}
		}}
	}}
	return phone.Sheet{TestID: "subagent-transcript-dialog", Open: open, OnClose: func() { viewer.Set(state.SubagentRef{}) }, Title: func() string {
		label, _ := reviewdata.SubagentLabel(subagent())
		return reviewdata.NonEmpty(label, locales.SubagentsTitle(cx))
	}, Trailing: back, Children: []core.Node{
		core.Show{When: func() bool { return subagent().ID != "" }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(func() string {
				text := reviewdata.SubagentStatusLabel(cx, subagent().Status)
				if _, kind := reviewdata.SubagentLabel(subagent()); kind != "" {
					text += " · " + kind
				}
				return text
			}, phone.TypeMeta, func() core.Color {
				if subagent().Status == protocol.ProviderSubagentFailed {
					return colors.Danger()
				}
				return colors.Muted()
			}, 1))
		}},
		// Another transcript gets steps of its own, as both number theirs from one.
		core.Each(func() []state.SubagentRef { return []state.SubagentRef{shown.Get()} }, func(ref state.SubagentRef) state.SubagentRef { return ref }, func(cx *core.Scope, ref func() state.SubagentRef, _ func() int) core.Node {
			return subagentSteps(cx, app, core.Untracked(cx, ref))
		}),
	}}
}

func subagentSteps(cx *core.Scope, app *state.AppState, ref state.SubagentRef) core.Node {
	rows := app.SubagentTimelineSignal(ref.ParentSessionID, ref.SubagentID)
	steps := core.NewMemoFunc(cx, func() []chatview.Step { return chatview.Steps(rows.Get()) }, nil).Get
	return core.Show{When: func() bool { return len(steps()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return phone.Pad(0, phone.Label(func() string { return locales.SubagentTranscriptEmpty(cx) }, phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(12, 0)}), phone.ColorsOf(cx).Muted, 0))
	}, Else: func(cx *core.Scope) core.Node {
		return core.View{TestID: "subagent-transcript", Style: core.Style{Padding: core.Edges{Top: 4, Bottom: 16}}, Children: []core.Node{
			core.EachFunc(steps, func(s chatview.Step) string { return s.Key }, EqualStep, func(cx *core.Scope, step func() chatview.Step, _ func() int) core.Node {
				return SubagentStep(cx, app, step, ref.SubagentID)
			}),
		}}
	}}
}

// SubagentStep is a tool call or a task list as the conversation's steps show them, and everything else that was said or thought in full. subagent is whose timeline it is in, as for StepRow.
func SubagentStep(cx *core.Scope, app *state.AppState, step func() chatview.Step, subagent string) core.Node {
	text := func() string { return strings.TrimSpace(step().Row().Item.Text) }
	var said core.Node
	switch core.Untracked(cx, step).Row().Item.Type {
	case protocol.TimelineToolCall, protocol.TimelineTodo:
		return StepRow(cx, app, step, subagent)
	case protocol.TimelineReasoning:
		said = phone.Label(text, phone.TypeBody, phone.ColorsOf(cx).Muted, 0)
	default:
		said = PhoneText(cx, app, text, func() bool { return step().Row().Item.Streaming }, true, nil)
	}
	return core.View{Style: core.Style{Padding: core.Symmetric(10, phone.Inset)}, Children: []core.Node{said}}
}
