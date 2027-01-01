//go:build !js

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// An app that nobody set up looks as the rest of the computer or the phone does.
func TestTheLookIsTheSystemsUntilOneIsPicked(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{}
	})
	var got string
	app.Post(func() { got = s.AppearancePref.GetUntracked() })
	app.Settle()
	if got != "system" {
		t.Fatalf("a new app has the look %q", got)
	}
}
