//go:build !js

package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	ade "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop"
	"testing"
)

func TestProductViews(t *testing.T) {
	for _, name := range []string{"studio", "desktop"} {
		t.Run(name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				opts := state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true, StudioApp: name == "studio"}
				if opts.StudioApp {
					return RootWithOptions(cx, opts)
				}
				return ade.RootWithOptions(cx, opts)
			}, nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop))
			app.Settle()
			app.Screenshot(name)
		})
	}
}
