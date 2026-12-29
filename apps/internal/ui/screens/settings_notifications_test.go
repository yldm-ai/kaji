//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
)

// TestSoundFileIsOfferedWhereItCanBeKept opens the choice of a notification sound. A browser gives a page the contents of a chosen file but not where it is, so choosing one did nothing there.
func TestSoundFileIsOfferedWhereItCanBeKept(t *testing.T) {
	for name, tc := range map[string]struct {
		os      core.OS
		offered bool
	}{"browser": {core.OSWeb, false}, "Mac": {core.OSMacOS, true}} {
		t.Run(name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				motion.Flat.Provide(cx, func() bool { return true })
				s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				_ = s.NotificationSound.Set(true)
				return core.Scroll{Children: []core.Node{settingsNotifications(cx, s)}}
			}, nsgotest.Size(1000, 1600), nsgotest.Environment(core.Environment{OS: tc.os, Idiom: core.IdiomDesktop, Locale: "en"}))
			app.Settle()
			app.Press("id:settings-notify-sound-picker")
			app.WaitFor("text:Chime", 3*time.Second)
			if got := app.Exists(`text:"Choose file…"`); got != tc.offered {
				t.Errorf("a file of one's own is offered: %v", got)
			}
		})
	}
}
