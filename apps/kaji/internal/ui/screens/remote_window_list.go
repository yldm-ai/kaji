package screens

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteWindows is the menu of the windows open on the host: a press brings one to the front.
func remoteWindows(cx *core.Scope, rd *state.RemoteDesktopState) core.Node {
	windows := rd.Windows
	cx.Effect(func() {
		if st := rd.Status.Get(); rd.Open.Get() && st != nil && st.Enabled {
			cx.Untrack(windows.Load)
		}
	})
	return core.Show{
		When: func() bool {
			return windows.Known.Get() && !protocol.RemoteDisplay{ID: rd.DisplayID.Get()}.IsDevice()
		},
		Then: func(cx *core.Scope) core.Node {
			return motion.Menu{
				TestID:    "remote-desktop-windows",
				LabelFunc: func() string { return locales.RemoteDesktopWindows(cx) },
				Align:     core.AlignEnd,
				MaxHeight: 420,
				Face:      remoteRoundFace(cx, lucide.AppWindow),
				OnOpenChange: func(is bool, _ base.Reason) {
					if is {
						windows.Load()
					}
				},
				Children: []core.Node{
					core.Show{When: func() bool { return len(windows.List.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Padding: core.Edges{Left: 12, Right: 12, Top: 8, Bottom: 8}}, Children: []core.Node{
							core.Text{TestID: "remote-windows-none", ContentFunc: func() string { return locales.RemoteWindowsNone(cx) }, Style: ui.TypeCaption, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)},
						}}
					}},
					core.Each(windows.List.Get, func(w protocol.RemoteWindow) string { return w.ID }, func(cx *core.Scope, w func() protocol.RemoteWindow, at func() int) core.Node {
						return remoteWindowItem(cx, rd, w, at)
					}),
				},
			}
		},
	}
}

func remoteWindowItem(cx *core.Scope, rd *state.RemoteDesktopState, w func() protocol.RemoteWindow, at func() int) core.Node {
	return motion.MenuItem{
		TestID: "remote-window-" + strconv.Itoa(core.Untracked(cx, at)),
		TextFunc: func() string {
			if title := w().Title; title != "" {
				return title
			}
			return w().App
		},
		Checked:  func() bool { return w().Front },
		OnSelect: func() { rd.Windows.Show(w()) },
		Trailing: core.Text{
			ContentFunc: func() string {
				switch win := w(); {
				case win.Minimized && win.Title == "":
					return locales.RemoteWindowMinimized(cx)
				case win.Minimized:
					return win.App + " · " + locales.RemoteWindowMinimized(cx)
				case win.Title == "":
					return ""
				default:
					return win.App
				}
			},
			MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{Margin: core.Edges{Left: 16}, FlexShrink: core.NoShrink}), StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted),
		},
	}
}
