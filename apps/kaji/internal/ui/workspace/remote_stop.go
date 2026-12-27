package workspace

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteStopText says in the app's language whether a subagent on another computer has stopped with the session it works for.
func RemoteStopText(cx *core.Scope, s protocol.RemoteStop) string {
	name := cmp.Or(s.Title, s.SessionID)
	switch s.State {
	case protocol.RemoteStopWaiting:
		return locales.RemoteStopWaiting(cx, name, s.HostName)
	case protocol.RemoteStopLeft:
		return locales.RemoteStopLeft(cx, name, s.HostName)
	case protocol.RemoteStopOff:
		return locales.RemoteStopOff(cx, name, s.HostName)
	case protocol.RemoteStopRefused:
		return locales.RemoteStopRefused(cx, name, s.HostName)
	case protocol.RemoteStopGone:
		return locales.RemoteStopGone(cx, name, s.HostName)
	}
	return locales.RemoteStopStopped(cx, name, s.HostName)
}

// RemoteStopIcon is the icon beside that text.
func RemoteStopIcon(s protocol.RemoteStop) func() *core.SVG {
	switch s.State {
	case protocol.RemoteStopWaiting, protocol.RemoteStopOff:
		return lucide.CloudOff
	case protocol.RemoteStopRefused, protocol.RemoteStopGone:
		return lucide.TriangleAlert
	case protocol.RemoteStopLeft:
		return lucide.CircleArrowRight
	}
	return lucide.CircleStop
}

// remoteStopRow is the timeline notice about it. Such a row never changes once appended.
func remoteStopRow(cx *core.Scope, s protocol.RemoteStop) core.Node {
	color := func() core.Color {
		if s.GoesOn() {
			return theme.StatusWarning(cx.Dark())
		}
		return ui.ColorsOf(cx).Muted()
	}
	return core.View{
		TestID: "remote-stop-row",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			theme.Icon(RemoteStopIcon(s), 13, color),
			noticeText(func() string { return RemoteStopText(cx, s) }, color),
		},
	}
}
