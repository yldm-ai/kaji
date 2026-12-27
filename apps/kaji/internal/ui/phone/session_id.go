package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// SessionID shows the id of a session, which a tap copies. It is absent while there is none. The line is slim, so its target reaches over its edges.
func SessionID(cx *core.Scope, app *state.AppState, testID string, id func() string) core.Node {
	return core.Show{When: func() bool { return id() != "" }, Then: func(cx *core.Scope) core.Node {
		colors := ColorsOf(cx)
		return base.Button{TestID: testID, LabelFunc: func() string { return locales.SessionIdCopy(cx, id()) }, OnPress: func(core.PressEvent) {
			app.CopySessionID(core.Untracked(cx, id))
			cx.PlayHaptic(core.HapticLight)
		},
			HitSlop: core.Edges{Top: 6, Bottom: 10},
			Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinHeight: core.Pt(28), MinWidth: core.Pt(Target), MaxWidth: core.Pct(100)}, StyleFunc: Pressed(cx),
			Children: []core.Node{
				Label(id, TypeMono.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Muted, 1),
				theme.Icon(lucide.Copy, 14, colors.Faint),
			}}
	}}
}
