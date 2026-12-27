package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ChatAnswerText says in the app's language who answered a request of the session in a chat service.
func ChatAnswerText(cx *core.Scope, a protocol.ChatAnswer) string {
	switch a.Decision {
	case protocol.ChatAllowed:
		return locales.ChatAnswerAllowed(cx, a.Who(), a.Service.ChatName(), a.Subject)
	case protocol.ChatDenied:
		return locales.ChatAnswerDenied(cx, a.Who(), a.Service.ChatName(), a.Subject)
	case protocol.ChatAnswered:
		return locales.ChatAnswerAnswered(cx, a.Who(), a.Service.ChatName(), a.Subject, a.Answer)
	}
	return a.Text()
}

// ChatAnswerIcon is the icon beside that text.
func ChatAnswerIcon(a protocol.ChatAnswer) func() *core.SVG {
	switch a.Decision {
	case protocol.ChatAllowed:
		return lucide.ShieldCheck
	case protocol.ChatDenied:
		return lucide.ShieldX
	}
	return lucide.MessageCircle
}

// chatAnswerRow is the timeline notice about it. Such a row never changes once appended.
func chatAnswerRow(cx *core.Scope, a protocol.ChatAnswer) core.Node {
	color := func() core.Color { return ui.ColorsOf(cx).Muted() }
	return core.View{
		TestID: "chat-answer-row",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			theme.Icon(ChatAnswerIcon(a), 13, color),
			noticeText(func() string { return ChatAnswerText(cx, a) }, color),
		},
	}
}
