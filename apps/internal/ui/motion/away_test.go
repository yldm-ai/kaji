package motion

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestScenesRestWhileAway counts the steps of a scene on a display that something else in the window keeps at its full rate, as a spinner does.
func TestScenesRestWhileAway(t *testing.T) {
	steps := 0
	loop := &gameloop.Loop{Rate: 60, OnDemand: true, MatchDisplayToRate: true}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var limit func(int) int
		loop.Update = func(time.Duration) { steps++; loop.Rate = limit(30) }
		limit, _ = StopWhileAway(cx, loop)
		loop.Run(cx)
		(&gameloop.Loop{Rate: 120}).Run(cx)
		return core.View{}
	}, nsgotest.Size(200, 200), nsgotest.DisplayRate(120))
	rate := func() int {
		before := steps
		app.Advance(10 * time.Second)
		return (steps - before) / 10
	}
	for _, c := range []struct {
		name    string
		idle    time.Duration
		advance time.Duration
		want    int
	}{
		{"while somebody is there", 0, time.Second, 30},
		{"after two minutes", 2 * time.Minute, 2 * time.Minute, awayRate},
		{"after ten minutes", 10 * time.Minute, 6 * time.Minute, 0},
		{"once somebody is back", 0, 2 * time.Second, 30},
	} {
		app.SetIdleTime(c.idle)
		app.Advance(c.advance)
		if got := rate(); got < c.want-1 || got > c.want+1 {
			t.Errorf("%s the scene takes %d steps a second, want %d", c.name, got, c.want)
		}
	}
}

func TestOfficeOpensWhileAway(t *testing.T) {
	var opening *core.Signal[bool]
	steps := 0
	loop := &gameloop.Loop{Rate: 60, Update: func(time.Duration) { steps++ }}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		opening = core.NewSignal(cx, true)
		StopAfterOpening(cx, loop, opening.Get)
		loop.Run(cx)
		return core.View{}
	}, nsgotest.Size(200, 200))
	app.SetIdleTime(10 * time.Minute)
	app.Advance(stopAfter + time.Second)
	before := steps
	app.Advance(time.Second)
	if steps == before {
		t.Fatal("idle pause froze the office before its first frame")
	}
	app.Post(func() { opening.Set(false) })
	app.Advance(time.Second)
	before = steps
	app.Advance(time.Second)
	if steps != before || !loop.Paused {
		t.Fatal("office kept running after opening on an idle computer")
	}
	app.SetIdleTime(0)
	app.Advance(2 * time.Second)
	if steps == before || loop.Paused {
		t.Fatal("office did not resume on input")
	}
}
