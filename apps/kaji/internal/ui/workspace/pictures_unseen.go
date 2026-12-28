package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PicturesUnseen warns below the attachments of a message that the chosen model cannot see its pictures.
func PicturesUnseen(cx *core.Scope, app *state.AppState, attachments func() []protocol.SessionAttachment) core.Node {
	return core.Show{
		When: func() bool { return app.ModelBlindToPictures(attachments()) != "" },
		Then: func(cx *core.Scope) core.Node {
			warning := func() core.Color { return theme.StatusWarning(cx.Dark()) }
			return core.View{
				TestID: "pictures-unseen",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
				Children: []core.Node{
					theme.Icon(lucide.EyeOff, 12, warning),
					noticeText(func() string { return locales.PicturesUnseen(cx, app.ModelBlindToPictures(attachments())) }, warning),
				},
			}
		},
	}
}
