package pages

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	uiworkspace "github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// alert is a schedule or a workflow that failed or waits for an approval, or a bot without a project for what it is asked.
func (c *controlPage) alert(cx *core.Scope, alert func() state.AutomationAlert, _ func() int) core.Node {
	app := c.app
	key, kind := alert().Key(), alert().Kind
	tint := c.colors.Danger
	offline := func() bool { return alert().Offline }
	host := func() string {
		if len(app.RemoteHosts()) == 0 {
			return ""
		}
		return phone.HostLine(cx, app, alert().HostID, "", offline())
	}
	var end core.Node
	if alert().CanDismiss() {
		end = phone.IconButton{TestID: "control-alert-done-" + key, Icon: lucide.Check, Size: 20, Label: func() string { return locales.InboxMarkDone(cx) }, Disabled: offline, OnPress: func() { app.DismissAutomationAlert(core.Untracked(cx, alert)) }}
	}
	if kind != state.AttentionFailed {
		tint = c.colors.Waiting
	}
	return phone.Notice{
		TestID: "control-alert-" + key, Icon: theme.AttentionGlyph(kind), Tint: tint, End: end,
		Title: func() string { return alert().Name },
		Children: []core.Node{
			phone.Label(func() string { return alert().Detail(cx) }, phone.TypeBody, c.colors.Muted, 3),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
				phone.Label(func() string {
					return phone.Spoken(theme.AttentionLabel(cx, kind), uiworkspace.MessageWhen(cx, app, alert().At), host())
				}, phone.TypeMeta.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), c.colors.Faint, 1),
				core.Show{When: func() bool { return !offline() }, Then: func(cx *core.Scope) core.Node {
					return phone.TextAction(cx, "control-alert-open-"+key, func() string { return locales.ShellOpen(cx) }, func() { app.OpenAutomationAlert(core.Untracked(cx, alert)) })
				}},
			}},
		},
	}
}
