package modals

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// QuickPrompt is the quick task panel for the saved prompt whose key was pressed (screens.QuickTask): the workspace it works in, what it asks for, and Run.
func QuickPrompt(cx *core.Scope, app *state.AppState, panel screens.QuickPanel) core.Node {
	colors, p := ui.ColorsOf(cx), app.Prompts
	f := promptFormOf(cx, app, p.QuickForm, p.QuickWorkspace.Get, p.RunQuick)
	attach := f.Attach
	f.Attach = func(field protocol.PromptField, files []state.CardFile) {
		// The window to pick files in took the focus, which hides the panel.
		panel.Show()
		attach(field, files)
	}
	description := func() string {
		if form := p.QuickForm(); form != nil {
			return form.Prompt.Description
		}
		return ""
	}
	run := func() {
		if core.Untracked(cx, func() bool { return p.QuickWorkspace.Get() != "" && !p.QuickRunning.Get() }) {
			f.Submit()
		}
	}
	cx.OnKey("enter", run)
	cx.OnKeyWith("mod+enter", core.KeyOptions{When: core.KeyAlways}, run)
	cx.Post(f.First.Focus)
	return core.Group{
		core.View{
			TestID:    "quick-prompt",
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 12, Right: 10, Bottom: 10, Left: 16}, Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
			Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
					theme.Textf(func() string {
						if form := p.QuickForm(); form != nil {
							return form.Prompt.DisplayTitle()
						}
						return ""
					}, 14, ui.Semibold, colors.Text),
					core.Show{When: func() bool { return description() != "" }, Then: func(cx *core.Scope) core.Node {
						return theme.Textf(description, 12, ui.Regular, colors.Muted)
					}},
				}},
				motion.IconButton{TestID: "quick-prompt-close", Icon: lucide.X, Size: 26, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: func() {
					p.CloseQuick()
					panel.Hide()
				}},
			},
		},
		core.ScrollView{TestID: "quick-prompt-fields", Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{Gap: 12, Padding: core.All(16)}, Children: []core.Node{
				core.Show{When: func() bool { return !f.Listing.Get() }, Then: func(cx *core.Scope) core.Node {
					return quickPromptWorkspace(cx, app, f)
				}},
				promptFormBody(cx, app, p.QuickForm, p.QuickWorkspace.Get, f, panel.Open),
			}},
		}},
		core.Show{When: func() bool { return p.QuickProblem.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "quick-prompt-problem", Style: core.Style{Padding: core.Symmetric(6, 16)}, Children: []core.Node{theme.Textf(p.QuickProblem.Get, 12, ui.Regular, colors.Danger)}}
		}},
		core.View{
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 16), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} },
			Children: []core.Node{
				core.View{Children: []core.Node{promptUsesButton(cx, f)}},
				motion.Action{
					TestID: "quick-prompt-run", TextFunc: f.SubmitLabel, Variant: ui.ButtonPrimary, Size: ui.SizeSmall,
					Disabled: func() bool { return !f.Ready() || p.QuickWorkspace.Get() == "" || p.QuickRunning.Get() }, OnPress: run,
				},
			},
		},
	}
}

// quickPromptWorkspace picks where the prompt works, as the panel stands over other apps and not over a workspace.
func quickPromptWorkspace(cx *core.Scope, app *state.AppState, f formdata.PromptForm) core.Node {
	p := app.Prompts
	label := func() string { return locales.SavedPromptWorkspace(cx) }
	return formdata.ModalField(cx, label, "", motion.Select[string]{
		TestID: "quick-prompt-workspace", Value: p.QuickWorkspace.Get, LabelFunc: label, Searchable: true,
		OnChange: func(id string) {
			if id == p.QuickWorkspace.GetUntracked() {
				return
			}
			if form := core.Untracked(cx, p.QuickForm); form != nil {
				// A session of another workspace could not read the files.
				for _, field := range form.Prompt.Fields {
					if field.TakesFiles() {
						f.Set(field.Name, "")
					}
				}
			}
			p.QuickWorkspace.Set(id)
		},
		OptionsFunc: func() []ui.Option[string] {
			var out []ui.Option[string]
			for _, w := range p.QuickWorkspaces() {
				out = append(out, ui.Option[string]{Value: w.ID, Label: w.Title})
			}
			return out
		},
	})
}
