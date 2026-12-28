// Command studio starts Kaji Studio. Its world embeds the same console that Desktop opens directly.
package main

import (
	"os"
	"runtime"
	"runtime/debug"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/applog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	ade "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uiserver"
	_ "github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func Root(cx *core.Scope) core.Node {
	return shell.RootWithOptions(cx, state.BootOptions{
		AutoStartLocal: true,
		DaemonURL:      os.Getenv("KAJI_DAEMON_URL"),
		LaunchStudio:   os.Getenv("KAJI_LAUNCH_STUDIO") == "1",
		StudioApp:      true,
	})
}

func main() {
	if sshtunnel.AnswerSSH() {
		return
	}
	// Leave room for the first WebGPU frame in wasm32's address space.
	const limit = 2800 << 20
	if runtime.GOOS == "js" && debug.SetMemoryLimit(-1) > limit {
		debug.SetMemoryLimit(limit)
	}
	importFromKaji()
	nsgo.Run(func(app *core.Scope) {
		applog.Start()
		uiserver.Start(app)
		desktop.SetMainWindowFrame(app, state.SavedWindowFrame(app))
		nsgo.SetMainView(app, Root)
	}, nsgo.WindowSize(1280, 820), nsgo.WindowMaximized(), nsgo.WindowTitleBar(core.TitleBarHidden, 0), nsgo.WindowConstraints(ade.StudioWindowLimits))
}
