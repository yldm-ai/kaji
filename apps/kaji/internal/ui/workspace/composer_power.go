package workspace

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Composer power tools (T3 Code): Send's ▾ with the stash, the floating Quote button over a selected response, and the chips of quoted responses and files, review comments and session references.

// RunComposerAction performs a composer keyboard action (state.ScopeComposer) in the main composer.
func RunComposerAction(app *state.AppState, id string) {
	if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
		a.Run(app)
	}
}

// AttachmentUndoKey has the undo key bring the last removed attachment back while the message box has the keyboard focus and undo's text is as it was then. At any other time the key stays the text's.
func AttachmentUndoKey(focused func() bool, undo state.AttachmentUndo) core.Node {
	return core.Show{When: func() bool { return focused() && undo.Can() }, Then: func(cx *core.Scope) core.Node {
		cx.OnKeyWith("mod+z", core.KeyOptions{When: core.KeyAlways}, undo.Undo)
		return core.Group{}
	}}
}

func ContextAttachmentIcon(a protocol.SessionAttachment) func() *core.SVG {
	switch a.Type {
	case protocol.AttachmentSessionRef:
		return lucide.Bot
	case protocol.AttachmentSideChatResult:
		return lucide.MessageSquareQuote
	case protocol.AttachmentReviewComment:
		return lucide.MessageSquareText
	case protocol.AttachmentFileQuote:
		return lucide.FileText
	case protocol.AttachmentTerminalQuote:
		return lucide.Terminal
	}
	return lucide.TextQuote
}

// sentQuoteChip shows a quoted excerpt of a response or file, side chat answer or review comment a sent prompt carried; it is not pressable, since the quote is the message's own context.
func sentQuoteChip(cx *core.Scope, att protocol.SessionAttachment) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 9), CornerRadius: 6, BorderWidth: 1, MaxWidth: core.Pct(100)},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} },
		Children: []core.Node{
			theme.Icon(ContextAttachmentIcon(att), 12, colors.Muted),
			core.Text{Content: state.ContextAttachmentLabel(att), MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(320), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		},
	}
}

// quoteSelectionButton floats a Quote button over the text selected in rendered Markdown, an assistant response or a document; quote cites the selection in the composer (T3 Code AssistantSelectionToolbar). With ask, a second button asks about the selection in a side chat. The arrow behind them translates it and lists the saved prompts that are about a selected text.
func quoteSelectionButton(cx *core.Scope, app *state.AppState, selection *core.Signal[core.TextSelection], quote, ask func(text string)) core.Node {
	// A press outside the selected text clears the selection before the button under the pointer hears it, so the buttons keep the last one while the pointer is over them.
	kept := core.NewSignalFunc(cx, core.TextSelection{}, nil)
	over := false
	cx.Effect(func() {
		if sel := selection.Get(); isTextSelected(sel) || !over {
			kept.Set(sel)
		}
	})
	end := func() {
		over = false
		kept.Set(core.TextSelection{})
		selection.Set(core.TextSelection{})
	}
	selected := func() string {
		sel := kept.Get()
		if strings.TrimSpace(sel.Markdown) != "" {
			return sel.Markdown
		}
		return sel.Text
	}
	// The open menu takes the keyboard, and with it the selection in some views, so it keeps the text it was opened on.
	menu := core.NewSignalFunc(cx, core.TextSelection{}, nil)
	at := func() core.TextSelection {
		if held := menu.Get(); held.Bounds.Size.Height > 0 {
			return held
		}
		return kept.Get()
	}
	return core.Show{
		When: func() bool {
			return menu.Get().Bounds.Size.Height > 0 || isTextSelected(kept.Get())
		},
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			button := func(testID string, text func(*core.Scope) string, icon func() *core.SVG, use func(text string)) core.Node {
				return motion.Action{
					TestID:   testID,
					TextFunc: func() string { return text(cx) },
					Icon:     icon,
					Variant:  ui.ButtonSecondary,
					Style:    core.Style{CornerRadius: ui.RadiusControl},
					Size:     ui.SizeSmall,
					OnPress: func() {
						text := core.Untracked(cx, selected)
						end()
						use(text)
					},
				}
			}
			buttons := []core.Node{button("quote-selection", locales.ComposerQuote, lucide.TextQuote, quote)}
			if ask != nil {
				buttons = append(buttons, button("ask-selection", locales.SideChatAsk, lucide.MessageSquarePlus, ask))
			}
			buttons = append(buttons, selectionPrompts(cx, app, kept, menu, end))
			return core.View{
				// The buttons' own fill lets the text under them through.
				Style:        core.Style{Direction: core.Row, Gap: 4, Position: core.Absolute, ZIndex: 10, CornerRadius: ui.RadiusControl},
				OnMouseEnter: func(core.MouseEvent) { over = true },
				OnMouseLeave: func(core.MouseEvent) {
					over = false
					kept.Set(selection.GetUntracked())
				},
				StyleFunc: func() core.Style {
					b := at().Bounds
					// Above the selection, or below it when it starts at the top of the text.
					top := b.Origin.Y - 32
					if top < 0 {
						top = b.Origin.Y + b.Size.Height + 4
					}
					return core.Style{Top: core.Pt(top), Left: core.Pt(b.Origin.X), Background: colors.Surface()}
				},
				Children: buttons,
			}
		},
	}
}

// isTextSelected reports whether sel has words, and a place to float the buttons at.
func isTextSelected(sel core.TextSelection) bool {
	return sel.Bounds.Size.Height > 0 && strings.TrimSpace(sel.Markdown+sel.Text) != ""
}

// selectionPrompts lists the saved prompts that are about a selected text. The picked one goes into the composer with the text in its place, so the user can add to it before sending. menu holds the selection while the list is open, and end lets go of it.
func selectionPrompts(cx *core.Scope, app *state.AppState, selection, menu *core.Signal[core.TextSelection], end func()) core.Node {
	var held core.TextSelection
	done := func() {
		menu.Set(core.TextSelection{})
		end()
	}
	label := func() string { return locales.NavMore(cx) }
	return motion.Menu{
		TestID:    "selection-prompts",
		LabelFunc: label,
		Open:      func() bool { return menu.Get().Bounds.Size.Height > 0 },
		OnOpenChange: func(open bool, _ base.Reason) {
			if open {
				held = selection.GetUntracked()
				menu.Set(held)
			} else {
				done()
			}
		},
		Trigger: ui.Button{LabelFunc: label, Icon: lucide.ChevronDown, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Style: core.Style{CornerRadius: ui.RadiusControl}},
		Children: []core.Node{
			core.Show{When: func() bool { return app.Translations.Available() && app.SelectedSessionID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{TestID: "selection-translate", Icon: lucide.Languages, TextFunc: func() string { return locales.TranslateReply(cx) }, OnSelect: func() {
					done()
					app.Translations.TranslatePassage(app.SelectedSessionID.GetUntracked(), cmp.Or(strings.TrimSpace(held.Markdown), held.Text))
				}}
			}},
			core.Each(app.Prompts.OnSelection, func(sp protocol.SavedPrompt) string { return sp.Name }, func(cx *core.Scope, item func() protocol.SavedPrompt, _ func() int) core.Node {
				name := item().Name
				return motion.MenuItem{TestID: "selection-prompt-" + name, TextFunc: func() string { return item().DisplayTitle() }, OnSelect: func() {
					done()
					app.Prompts.InsertAbout(name, cmp.Or(strings.TrimSpace(held.Markdown), held.Text))
					app.Shell.FocusComposer.Set(true)
				}}
			}),
			core.Show{When: func() bool { return len(app.Prompts.OnSelection()) > 0 }, Then: func(*core.Scope) core.Node { return ui.MenuSeparator{} }},
			motion.MenuItem{TestID: "selection-prompt-new", Icon: lucide.Plus, TextFunc: func() string { return locales.SavedPromptNew(cx) }, OnSelect: func() {
				done()
				app.Prompts.OpenEditor(protocol.SavedPrompt{Body: "\n\n{{" + protocol.PromptVarSelection + "}}"})
			}},
		},
	}
}
