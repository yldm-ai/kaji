package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// saveConversationDialog asks what the file of a conversation is to hold, and saves it with the answer.
func saveConversationDialog(cx *core.Scope, app *state.AppState) core.Node {
	if s := sheetViews.Use(cx); s != nil {
		return s.SaveChat(cx, app)
	}
	choice := func(kind state.ConversationFile) core.Node {
		look := formdata.ConversationFileLook(kind)
		return motion.Action{TestID: look.TestID, TextFunc: func() string { return look.Text(cx) }, Icon: look.Icon, Variant: ui.ButtonOutline, OnPress: func() { app.SaveConversation(kind) }}
	}
	var choices []core.Node
	for _, kind := range state.ConversationFiles {
		choices = append(choices, choice(kind))
	}
	choices = append(choices, core.Show{When: app.ChatPicture.Available, Then: func(*core.Scope) core.Node { return choice(state.ConversationPicture) }})
	return motion.Dialog{
		TestID:       "save-conversation-dialog",
		Open:         app.Chat.SaveChoice.Get,
		OnOpenChange: func(open bool, _ base.Reason) { app.Chat.SaveChoice.Set(open) },
		TitleFunc:    func() string { return locales.ChatSaveTitle(cx) },
		StyleFunc:    responsiveDialogStyle(cx, core.Pt(360), core.Pt(400)),
		Children:     []core.Node{core.View{Style: core.Style{Gap: 8, Width: core.Pct(100)}, Children: choices}},
	}
}
