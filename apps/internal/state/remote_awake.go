package state

import "github.com/nsgo-dev/nsgo/core"

// stayOnWhileWatching keeps the display of a phone or tablet on while it shows another computer's screen, which its user may watch for minutes without a touch. A picture that stopped, or waits for the connection to come back, keeps nothing on. A computer follows its own setting.
func (r *RemoteDesktopState) stayOnWhileWatching(cx *core.Scope) {
	watching := core.NewMemo(cx, func() bool {
		switch cx.Env().OS() {
		case core.OSIOS, core.OSAndroid:
			return r.Open.Get() && r.Phase.Get() == RemoteDesktopLive
		}
		return false
	})
	cx.Effect(func() {
		if watching.Get() {
			// The next run of the effect releases it.
			cx.KeepAwake("Showing another computer's screen", core.KeepAwakeOptions{Display: true})
		}
	})
}
