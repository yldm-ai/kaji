//go:build !js

package shellkit

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
)

// Only Kaji Studio names a sheet as a mission. A client that is neither it nor laid out as an editor, as Kaji Muse, says one line.
func TestOnlyTheWorldNamesAMission(t *testing.T) {
	for name, world := range map[string]bool{"studio": true, "muse": false} {
		t.Run(name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				motion.Flat.Provide(cx, func() bool { return !world })
				return core.Dynamic(func(cx *core.Scope) core.Node {
					return Heading(cx, state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true}), "route", lucide.Compass, func() string { return "Skyport map" }, func() string { return "Step 1 of 5" })
				})
			})
			if !app.Exists("text:Step 1 of 5") {
				t.Fatal("the heading says no step")
			}
			if got := app.Exists("text:Skyport map"); got != world {
				t.Errorf("the mission's name shows: %v, want %v", got, world)
			}
		})
	}
}
