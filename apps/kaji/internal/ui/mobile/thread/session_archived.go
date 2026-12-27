package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// phoneArchivedNotice is sessionArchivedCallout on a phone.
func phoneArchivedNotice(cx *core.Scope, app *state.AppState) core.Node {
	archived := core.NewMemo(cx, app.SelectedSessionArchived).Get
	return core.Show{When: archived, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "session-archived", Icon: lucide.Archive, Tint: phone.ColorsOf(cx).Muted, Text: func() string { return locales.SessionIsArchived(cx) },
			ActionID: "session-restore", Action: func() string { return locales.SessionRestore(cx) }, Run: func() { app.RestoreSession(app.SelectedSessionID.GetUntracked()) }}
	}}
}
