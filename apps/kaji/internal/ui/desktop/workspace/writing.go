package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

type writingAction struct {
	id             string
	icon           func() *core.SVG
	label          func(*core.Scope) string
	prefix, suffix string
}

var writingActions = []writingAction{
	{"heading", lucide.Heading2, locales.WritingHeading, "## ", ""},
	{"bold", lucide.Bold, locales.WritingBold, "**", "**"},
	{"italic", lucide.Italic, locales.WritingItalic, "*", "*"},
	{"list", lucide.List, locales.WritingList, "- ", ""},
	{"ordered", lucide.ListOrdered, locales.WritingOrdered, "1. ", ""},
	{"task", lucide.ListChecks, locales.WritingTask, "- [ ] ", ""},
	{"quote", lucide.TextQuote, locales.ComposerQuote, "> ", ""},
	{"code", lucide.Code, locales.WritingCode, "`", "`"},
	{"block", lucide.SquareCode, locales.WritingBlock, "```\n", "\n```"},
	{"link", lucide.Link, locales.WritingLink, "[", "]()"},
}

// Ref and the native text field exchange UTF-16 offsets. Return the replacement and the range to edit next.
func (a writingAction) edit(text string, selection core.TextRange) (string, core.TextRange) {
	start, end := min(selection.Start, selection.End), max(selection.Start, selection.End)
	left, right := core.UTF16Offset(text, start), core.UTF16Offset(text, end)
	selected := text[left:right]
	start = core.UTF16Len(text[:left])
	prefix := a.prefix
	if (a.suffix == "" || a.id == "block") && left > 0 && text[left-1] != '\n' {
		prefix = "\n" + prefix
	}
	if a.suffix == "" {
		lines := strings.Split(selected, "\n")
		for i := 1; i < len(lines); i++ {
			if lines[i] == "" && i == len(lines)-1 {
				break
			}
			marker := a.prefix
			if a.id == "ordered" {
				marker = strconv.Itoa(i+1) + ". "
			}
			lines[i] = marker + lines[i]
		}
		selected = strings.Join(lines, "\n")
	}
	value := prefix + selected + a.suffix
	caret := start + core.UTF16Len(prefix)
	next := core.TextRange{Start: caret, End: caret + core.UTF16Len(selected)}
	if a.id == "link" && selected != "" {
		next.Start = next.End + 2
		next.End = next.Start
	}
	return value, next
}

// Keep the native input mounted so switching to preview preserves undo history, selection and attachments.
func writingDesk(cx *core.Scope, app *state.AppState, large *workspace.LargeEditor, editor *core.Ref, composer chat.Composer) core.Node {
	if !app.Workbench() {
		return composer
	}
	colors := ui.ColorsOf(cx)
	preview := core.NewSignal(cx, false)
	var selection core.TextRange
	composer.OnSelectionChange = func(r core.TextRange) { selection = r }
	cx.Effect(func() {
		app.ActiveHostID.Get()
		app.SelectedWorkspaceID.Get()
		app.SelectedSessionID.Get()
		cx.Untrack(func() { selection = core.TextRange{}; preview.Set(false) })
	})
	cx.Effect(func() {
		if !large.Expanded() {
			cx.Untrack(func() { preview.Set(false) })
		}
	})
	source := func() { preview.Set(false); editor.Focus() }
	tools := func(cx *core.Scope) core.Node {
		var controls []core.Node
		for _, action := range writingActions {
			controls = append(controls, motion.IconButton{
				TestID: "writing-" + action.id, Icon: action.icon, Size: 26, IconSize: 15, LabelFunc: func() string { return action.label(cx) },
				OnPress: func() {
					value, next := action.edit(app.ComposerDraft.GetUntracked(), selection)
					editor.Focus()
					editor.InsertText(value)
					editor.SetSelection(next.Start, next.End)
				},
			})
		}
		return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 2}, Children: controls}
	}
	toggle := func(cx *core.Scope) core.Node {
		if preview.Get() {
			cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, source)
			return motion.Action{TestID: "writing-source", TextFunc: func() string { return locales.EditorViewSource(cx) }, Icon: lucide.Code, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: source}
		}
		return motion.Action{TestID: "writing-preview", TextFunc: func() string { return locales.EditorViewPreview(cx) }, Icon: lucide.Eye, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { editor.Blur(); preview.Set(true) }}
	}
	return core.Group{
		core.Show{When: large.Expanded, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "writing-tools", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(3, 4)}, Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
					core.Show{When: preview.Get, Then: func(cx *core.Scope) core.Node {
						return theme.Textf(func() string { return locales.EditorViewPreview(cx) }, 13, ui.Medium, colors.Muted)
					}, Else: tools},
				}},
				core.Dynamic(toggle),
			}}
		}},
		core.Show{When: preview.Get, Then: func(cx *core.Scope) core.Node {
			return core.Scroll{TestID: "writing-rendered", Style: core.Style{CornerRadius: 12, BorderWidth: 1}, StyleFunc: func() core.Style {
				return core.Style{Height: core.Pt(composer.EditorHeight() + 50), Background: colors.Surface(), BorderColor: colors.Line()}
			}, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.All(16)}, Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						return ui.TextView{Markdown: app.ComposerDraft.Get(), Selectable: true}
					}),
				}},
			}}
		}},
		core.View{StyleFunc: func() core.Style {
			if preview.Get() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: []core.Node{composer}},
	}
}
