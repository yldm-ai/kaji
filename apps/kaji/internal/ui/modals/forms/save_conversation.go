package forms

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// ConversationChoice is how the dialog and the phone's sheet show one kind of file.
type ConversationChoice struct {
	TestID string
	Icon   func() *core.SVG
	Text   func(*core.Scope) string
}

func ConversationFileLook(kind state.ConversationFile) ConversationChoice {
	switch kind {
	case state.ConversationWhole:
		return ConversationChoice{"save-conversation-whole", lucide.ListTree, locales.ChatSaveWhole}
	case state.ConversationJSON:
		return ConversationChoice{"save-conversation-json", lucide.Braces, locales.ChatSaveJSON}
	case state.ConversationPicture:
		return ConversationChoice{"save-conversation-picture", lucide.Image, locales.ChatSavePicture}
	}
	return ConversationChoice{"save-conversation-messages", lucide.MessageSquareText, locales.ChatSaveMessages}
}
