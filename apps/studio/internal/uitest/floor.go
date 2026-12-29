//go:build !js

// Package uitest has the UI scenarios that show a part of Kaji Studio by itself. Those of the whole app lie in apps/internal/uitest.
package uitest

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/studio/internal/studio"
)

// StudioPinch pinches the floor closer and away again.
func StudioPinch(t *testing.T) {
	opts := []nsgotest.Option{nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop)}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return studio.View(cx, func() studio.Floor {
			return studio.Floor{Office: true, Room: "lobby"}
		}, func(int) {}, func(string) {})
	}, opts...)
	app.WaitFor("id:studio-floor", 5*time.Second)
	app.Advance(time.Second)
	app.Screenshot("studio/pinch-start")
	app.Pinch("id:studio-floor", 1, 1.2, 1.5)
	app.Advance(time.Second)
	app.Screenshot("studio/pinch-in")
	app.Pinch("id:studio-floor", 1, .8, 2.0/3)
	app.Advance(time.Second)
	app.Screenshot("studio/pinch-out")
}

// StudioReactions captures the same seat and framing across the six rigs and work phases.
func StudioReactions(t *testing.T) {
	if fixture.Headless() {
		t.Skip("requires the native 3D renderer")
	}
	var set func(string, int)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phase := core.NewSignal(cx, "building")
		look := core.NewSignal(cx, 14)
		set = func(value string, outfit int) { cx.Post(func() { phase.Set(value); look.Set(outfit) }) }
		return studio.View(cx, func() studio.Floor {
			c := studio.Crew{Room: "meeting", Phase: phase.Get(), Active: -1}
			if c.Phase == "talking" {
				c.Active = 1
			}
			c.Names[1], c.Employees[1], c.Looks[1] = "Ari", "employee-ari", look.Get()
			crews := &[12]studio.Crew{c}
			return studio.Floor{Room: c.Room, Names: c.Names, Active: c.Active, Selected: 1, Closeup: true, Menu: true, Office: true, Crews: crews}
		}, func(int) {}, func(string) {})
	}, nsgotest.Size(1220, 920), fixture.FocusingViews())
	app.WaitFor("id:studio-floor", 6*time.Second)
	// Match the 3.34 s blink cycle for seat 1 and let the camera settle before each series.
	for i, name := range []string{"ken", "mira", "luna", "scout", "pilot", "maker"} {
		look := []int{14, 13, 15, 16, 17, 18}[i]
		set("building", look)
		wait := 1270 * time.Millisecond
		if i > 0 {
			wait += 210 * time.Millisecond
		}
		app.Advance(wait)
		prefix := "reactions-" + name + "/"
		app.Screenshot(prefix + "building")
		app.Advance(248 * time.Millisecond)
		app.Screenshot(prefix + "blink")
		// Each blink falls at a different point in the speech cadence. Sample an open vowel before the next pause.
		vowel := []time.Duration{420, 360, 460, 130, 440, 380}[i] * time.Millisecond
		for j, phase := range []string{"talking", "stopped", "review", "idle"} {
			set(phase, look)
			app.Advance([...]time.Duration{vowel, 806*time.Millisecond - vowel, 403 * time.Millisecond, 403 * time.Millisecond}[j])
			app.Screenshot(prefix + phase)
		}
	}
}
