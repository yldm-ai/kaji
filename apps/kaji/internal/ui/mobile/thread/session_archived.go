package thread

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// phoneArchivedNotice is sessionArchivedCallout on a phone.
func phoneArchivedNotice(cx *core.Scope, app *state.AppState) core.Node {
	archived := core.NewMemo(cx, app.SelectedSessionArchived).Get
	return core.Show{When: archived, Then: func(cx *core.Scope) core.Node {
		sure, title, id := core.NewSignal(cx, false), "", ""
		return core.Group{
			phoneNotice{TestID: "session-archived", Icon: lucide.Archive, Tint: phone.ColorsOf(cx).Muted, Text: func() string { return workspace.ArchivedText(cx, app.SelectedSession()) },
				ActionID: "session-restore", Action: func() string { return locales.SessionRestore(cx) }, Run: func() { app.RestoreSession(app.SelectedSessionID.GetUntracked()) },
				More: func() []phone.ActionRow {
					return []phone.ActionRow{{TestID: "session-delete", Icon: lucide.Trash, Danger: true, Text: func() string { return locales.SessionDelete(cx) }, OnPress: func() {
						if a := core.Untracked(cx, app.SelectedSession); a != nil {
							id, title = a.ID, a.Title
							sure.Set(true)
						}
					}}}
				}},
			motion.AlertDialog{TestID: "session-delete-dialog", Open: sure.Get, OnOpenChange: func(open bool, _ base.Reason) { sure.Set(open) },
				TitleFunc: func() string { return locales.SessionDeleteTitle(cx, title) }, DescriptionFunc: func() string { return locales.SessionDeleteDetail(cx) },
				Actions: []ui.AlertAction{
					{TestID: "session-delete-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }},
					{TestID: "session-delete-confirm", Role: core.AlertDestructive, Variant: ui.ButtonDanger, TextFunc: func() string { return locales.SessionDelete(cx) }, OnPress: func() { app.DeleteSession(id) }},
				}},
		}
	}}
}
