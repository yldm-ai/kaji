// Command studio starts Kaji Studio. Its world embeds the same console that Desktop opens directly.
package main

import (
	"os"
	"runtime"
	"runtime/debug"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/internal/content/office"
	_ "github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/applog"
	"github.com/yldm-ai/kaji/apps/internal/system/uiserver"
	"github.com/yldm-ai/kaji/apps/studio/internal/shell"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func Root(cx *core.Scope) core.Node {
	return shell.RootWithOptions(cx, state.BootOptions{
		AutoStartLocal: true,
		DaemonURL:      os.Getenv("KAJI_DAEMON_URL"),
		LaunchStudio:   os.Getenv("KAJI_LAUNCH_STUDIO") == "1",
	})
}

func main() {
	if sshtunnel.AnswerSSH() || office.AnswerFormulas() {
		return
	}
	// Leave room for the first WebGPU frame in wasm32's address space.
	const limit = 2800 << 20
	if runtime.GOOS == "js" && debug.SetMemoryLimit(-1) > limit {
		debug.SetMemoryLimit(limit)
	}
	importFromKaji()
	nsgo.Run(appMain(Root), nsgo.WindowSize(1280, 820), nsgo.WindowMaximized(), nsgo.WindowTitleBar(core.TitleBarHidden, shell.Client.TitleBarHeight), nsgo.WindowConstraints(shell.Client.Limits))
}

// The saved regular frame is the restore target of the maximized main window.
func appMain(view func(cx *core.Scope) core.Node) func(app *core.Scope) {
	return func(app *core.Scope) {
		applog.Start()
		uiserver.Start(app)
		desktop.SetMainWindowFrame(app, state.SavedWindowFrame(app))
		nsgo.SetMainView(app, view)
	}
}
