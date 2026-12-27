package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/portraits"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionFace is the round face of a session's agent: that of the bot whose session it is, or the one its replies have when bot is the zero Bot.
func SessionFace(cx *core.Scope, app *state.AppState, bot func() protocol.Bot, size core.Points) core.Node {
	return core.Show{When: func() bool { return bot().ID != "" }, Then: func(*core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), FlexShrink: core.NoShrink}, AccessibilityElementsHidden: func() bool { return true }, Children: []core.Node{
			portraits.Circle(cx, size, func() string { return portraits.LeadFace("lounge", bot().Name) }),
		}}
	}, Else: func(*core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(ui.ColorsOf(cx).Inset), Children: []core.Node{motion.Portrait("ken", size)}}
	}}
}
