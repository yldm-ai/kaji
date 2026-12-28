package modals

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// topicNameDialog names a new topic for a workspace, or gives a topic another name.
func topicNameDialog(cx *core.Scope, app *state.AppState) core.Node {
	draft := core.NewSignal(cx, "")
	cx.Effect(func() {
		if edit := app.Topics.Edit.Get(); edit != nil {
			draft.Set(edit.Topic)
		}
	})
	title := func() string {
		if edit := app.Topics.Edit.Get(); edit != nil && edit.Topic == "" {
			return locales.TopicNew(cx)
		}
		return locales.TopicRename(cx)
	}
	save := func() { app.Topics.SaveEdit(draft.GetUntracked()) }
	if s := sheetViews.Use(cx); s != nil {
		return s.TopicName(cx, app, title, draft, save)
	}
	return motion.Dialog{
		TestID:    "topic-name-dialog",
		Open:      func() bool { return app.Topics.Edit.Get() != nil },
		TitleFunc: title,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.Topics.Edit.Set(nil)
			}
		},
		OnConfirm: save,
		Children: []core.Node{core.View{Style: core.Style{MinWidth: core.Pt(300)}, Children: []core.Node{
			motion.Input{TestID: "topic-name-input", Value: draft.Get, OnChange: draft.Set, OnSubmit: func(string) { save() }, AutoFocus: true, LabelFunc: func() string { return locales.TopicName(cx) }},
		}}},
		Footer: []core.Node{
			motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonSecondary, OnPress: func() { app.Topics.Edit.Set(nil) }},
			motion.Action{TestID: "topic-name-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Disabled: func() bool { return strings.TrimSpace(draft.Get()) == "" }, OnPress: save},
		},
	}
}
