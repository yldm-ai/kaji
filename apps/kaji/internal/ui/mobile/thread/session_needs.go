package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
)

// phoneNeedsNotice is sessionNeedsCallout on a phone.
func phoneNeedsNotice(cx *core.Scope, app *state.AppState) core.Node {
	text := core.NewMemo(cx, func() string { return workspace.NeedsText(cx, app.SelectedSession()) }).Get
	return core.Show{When: func() bool { return text() != "" }, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "session-needs", Icon: lucide.MessageCircleQuestionMark, Tint: phone.ColorsOf(cx).Waiting, Text: text}
	}}
}
