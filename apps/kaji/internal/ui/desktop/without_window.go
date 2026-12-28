package desktop

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// trayGrace is how long a hidden window waits for a tray icon before it comes back: a desktop that is starting, or whose panel restarts, takes the icon a little later.
const trayGrace = 10 * time.Second

// keepWithoutWindow keeps Kaji running when the user closes its main window, as long as there is a way back to it: the Dock on macOS, elsewhere and for a user who hid Kaji there the tray icon while the desktop shows one. The window only hides, since the notifications, the quick task panel, the pet and the agents' browser live in it, and quitting still asks as before. Without a way back closing it ends the app. A start at login opens no window when the user chose so.
func keepWithoutWindow(cx *core.Scope, app *state.AppState, window *desktop.Window, tray *desktop.Tray) {
	if window == nil {
		return
	}
	// Tracked: a desktop may tell late that it shows no tray icons, or stop showing them.
	reachable := func() bool { return cx.Env().OS() == core.OSMacOS && !app.HideDock.Get() || tray.Visible() }
	window.OnClosing(cx, func(c *desktop.WindowClosing) {
		if reachable() {
			c.Cancel()
			window.Hide()
		}
	})
	if desktop.LaunchedAtLogin(cx) && app.StartHidden.GetUntracked() && reachable() {
		window.Hide()
	}
	cx.Effect(func() {
		if !window.Visible() && !reachable() {
			cx.AfterFunc(trayGrace, window.Focus)
		}
	})
}

// followDock leaves Kaji out of the Dock of a Mac, or has it there again, as the user chose.
func followDock(cx *core.Scope, app *state.AppState, window *desktop.Window) {
	if cx.Env().OS() != core.OSMacOS {
		return
	}
	hidden, started := false, false
	cx.Effect(func() {
		if hide := app.HideDock.Get(); hide != hidden {
			hidden = hide
			desktop.SetDockVisible(cx, !hide)
			// An app that leaves the Dock is no longer the active one, so its window would go behind others while the user still looks at the switch.
			if started && hide && window != nil && core.Untracked(cx, window.Visible) {
				window.Focus()
			}
		}
		started = true
	})
}

// bringBack shows the main window in front: after closing it hid it, and also from the Dock and from behind other windows, where it still counts as visible.
func bringBack(window *desktop.Window) {
	if window != nil {
		window.Focus()
	}
}
