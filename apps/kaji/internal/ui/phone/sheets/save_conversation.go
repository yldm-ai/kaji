package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// SaveConversationSheet asks what the file of a conversation is to hold.
func SaveConversationSheet(cx *core.Scope, app *state.AppState) core.Node {
	var rows []core.Node
	for _, kind := range state.ConversationFiles {
		look := formdata.ConversationFileLook(kind)
		rows = append(rows, phone.ActionRow{TestID: look.TestID, Icon: look.Icon, Text: func() string { return look.Text(cx) }, OnPress: func() { app.SaveConversation(kind) }})
	}
	return phone.Sheet{TestID: "save-conversation-dialog", Open: app.Chat.SaveChoice.Get, OnClose: func() { app.Chat.SaveChoice.Set(false) }, Title: func() string { return locales.ChatSaveTitle(cx) }, Children: []core.Node{phone.Actions(cx, rows...)}}
}
