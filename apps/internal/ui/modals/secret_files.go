package modals

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// secretFilesDialog asks whether the files that look like secrets belong into the commit of every change that they stopped. Return leaves them out.
func secretFilesDialog(cx *core.Scope, app *state.AppState) core.Node {
	asked := app.Ship.Secrets
	answer := func(how protocol.SecretFiles) func() {
		return func() {
			if q := asked.GetUntracked(); q != nil {
				q.Answer(how)
			}
		}
	}
	return motion.AlertDialog{
		TestID:    "ship-secrets-dialog",
		Open:      func() bool { return asked.Get() != nil },
		TitleFunc: func() string { return locales.ShipSecretsTitle(cx) },
		DescriptionFunc: func() string {
			q := asked.Get()
			if q == nil {
				return ""
			}
			const most = 8
			names := q.Files
			if len(names) > most {
				names = append(append([]string(nil), names[:most-1]...), locales.RewindFilesMore(cx, strconv.Itoa(len(names)-most+1)))
			}
			return strings.Join(names, "\n")
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				asked.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{TestID: "ship-secrets-cancel", Role: core.AlertCancel, Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { asked.Set(nil) }},
			{TestID: "ship-secrets-include", Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ShipSecretsInclude(cx) }, OnPress: answer(protocol.SecretFilesInclude)},
			{TestID: "ship-secrets-leave-out", Default: true, Variant: ui.ButtonPrimary, TextFunc: func() string { return locales.ShipSecretsLeaveOut(cx) }, OnPress: answer(protocol.SecretFilesLeaveOut)},
		},
	}
}
