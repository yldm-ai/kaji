package motion

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

const (
	awayAfter = time.Minute
	awayRate  = 10
	// stopAfter is when a scene that only decorates stops altogether.
	stopAfter = 5 * time.Minute
)

// RestWhileAway steps loop's scene awayRate times a second once nobody has used the computer for awayAfter, until somebody does. The steps get longer, so people in the scene walk as fast as before. The scenes draw every step, so the rate of the steps holds on any display: DrawRate alone only asks the display to slow down, which it does not while anything else in the window moves. A loop that sets its own Rate passes it through the returned limit. Phones do not tell how long nobody touched them, and turn the screen off by themselves.
func RestWhileAway(cx *core.Scope, loop *gameloop.Loop) (limit func(rate int) int) {
	full, resting := loop.Rate, false
	desktop.WatchIdle(cx, awayAfter, func(away bool) {
		resting = away
		if away {
			full, loop.Rate = loop.Rate, awayRate
		} else {
			loop.Rate = full
		}
		loop.MarkDirty()
	})
	return func(rate int) int {
		if resting {
			full = rate
			return min(rate, awayRate)
		}
		return rate
	}
}

// StopWhileAway pauses an idle scene until the system reports activity or the scene receives input.
func StopWhileAway(cx *core.Scope, loop *gameloop.Loop) (limit func(rate int) int, wake func()) {
	return StopAfterOpening(cx, loop, nil)
}

// StopAfterOpening also keeps the clock running through the first frame and its fade.
func StopAfterOpening(cx *core.Scope, loop *gameloop.Loop, opening func() bool) (limit func(rate int) int, wake func()) {
	away := core.NewSignal(cx, false)
	responding := core.NewSignal(cx, false)
	desktop.WatchIdle(cx, stopAfter, away.Set)
	cx.Effect(func() { loop.SetPaused(away.Get() && !responding.Get() && (opening == nil || !opening())) })

	// A window can receive input before the system idle counter resets, or without resetting it at all. Let a command finish, then put an unattended scene back to sleep.
	var stop func() bool
	wake = func() {
		if !away.GetUntracked() {
			return
		}
		if stop != nil {
			stop()
		}
		responding.Set(true)
		cx.Run(func() {
			stop = cx.AfterFunc(15*time.Second, func() { responding.Set(false) })
		})
	}
	return RestWhileAway(cx, loop), wake
}
