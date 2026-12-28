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
	// inserted is the caret that the field reports after an action put its text there, before it selects the range to edit next. The field does not report that range, so the action keeps it.
	inserted := core.TextRange{Start: -1}
	composer.OnSelectionChange = func(r core.TextRange) {
		own := r == inserted
		inserted = core.TextRange{Start: -1}
		if !own {
			selection = r
		}
	}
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
					caret := min(selection.Start, selection.End) + core.UTF16Len(value)
					editor.Focus()
					// The text replaces the very range that it was made from.
					editor.SetSelection(selection.Start, selection.End)
					editor.InsertText(value)
					editor.SetSelection(next.Start, next.End)
					selection, inserted = next, core.TextRange{Start: caret, End: caret}
				},
			})
		}
		return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 2}, Children: controls}
	}
	// Keep both rows in layout, including wrapped actions and attachment chips, so the conversation stays put in preview.
	sourceStyle := func() core.Style {
		if preview.Get() {
			return core.Style{Visibility: core.VisibilityHidden}
		}
		return core.Style{}
	}
	fill := core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}
	return core.Group{
		core.Show{When: large.Expanded, Then: func(cx *core.Scope) core.Node {
			row := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(3, 4)}
			return core.View{TestID: "writing-tools", Children: []core.Node{
				core.View{Style: row, StyleFunc: sourceStyle, Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{tools(cx)}},
					motion.Action{TestID: "writing-preview", TextFunc: func() string { return locales.EditorViewPreview(cx) }, Icon: lucide.Eye, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { editor.Blur(); preview.Set(true) }},
				}},
				core.Show{When: preview.Get, Then: func(cx *core.Scope) core.Node {
					cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, source)
					header := fill
					header.Direction, header.AlignItems, header.Padding = row.Direction, row.AlignItems, row.Padding
					header.JustifyContent = core.JustifySpaceBetween
					return core.View{Style: header, Children: []core.Node{
						theme.Textf(func() string { return locales.EditorViewPreview(cx) }, 13, ui.Medium, colors.Muted),
						motion.Action{TestID: "writing-source", TextFunc: func() string { return locales.EditorViewSource(cx) }, Icon: lucide.Code, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: source},
					}}
				}},
			}}
		}},
		core.View{Children: []core.Node{
			core.View{TestID: "writing-input", StyleFunc: sourceStyle, Children: []core.Node{composer}},
			core.Show{When: preview.Get, Then: func(cx *core.Scope) core.Node {
				box := fill
				box.CornerRadius, box.BorderWidth = 12, 1
				return core.Scroll{TestID: "writing-rendered", Style: box, StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
				}, Children: []core.Node{
					core.View{Style: core.Style{Padding: core.All(16)}, Children: []core.Node{
						core.Dynamic(func(cx *core.Scope) core.Node {
							return ui.TextView{Markdown: app.ComposerDraft.Get(), Selectable: true}
						}),
					}},
				}}
			}},
		}},
	}
}
