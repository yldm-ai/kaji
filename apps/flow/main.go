// Command flow starts Kaji Flow.
package main

import (
	"os"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/flow/internal/shell"
	_ "github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/applog"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func Root(cx *core.Scope) core.Node {
	return shell.RootWithOptions(cx, state.BootOptions{AutoStartLocal: true, DaemonURL: os.Getenv("KAJI_DAEMON_URL")})
}

func main() {
	if sshtunnel.AnswerSSH() {
		return
	}
	nsgo.Run(func(app *core.Scope) {
		applog.Start()
		desktop.SetMainWindowFrame(app, state.SavedWindowFrame(app))
		nsgo.SetMainView(app, Root)
	}, nsgo.WindowSize(1380, 840), nsgo.WindowConstraints(shell.Client.Limits))
}
