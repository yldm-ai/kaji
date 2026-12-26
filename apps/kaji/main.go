package main

import (
	_ "embed"
	"fmt"
	"os"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localbuild"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/frame"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	_ "github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

//go:embed nsgo.yaml
var projectConfig []byte

// Root is Kaji Studio. Kaji Desktop has its own executable in desktop.
func Root(cx *core.Scope) core.Node {
	opts := frame.LaunchOptions(projectConfig, developmentRevision)
	opts.LaunchStudio = os.Getenv("KAJI_LAUNCH_STUDIO") == "1"
	return shell.RootWithOptions(cx, opts)
}

var developmentRevision string

func main() {
	if developmentRevision != "" && len(os.Args) == 2 && os.Args[1] == "--kaji-development-probe" {
		if os.Getenv("KAJI_DESKTOP_PROBE") == "1" && (core.App().ID != "dev.yldm.kaji" || core.App().Name != "Kaji") {
			fmt.Fprint(os.Stderr, "unexpected desktop application identity")
			return
		}
		fmt.Printf("%s %d", developmentRevision, protocol.ProtocolVersion)
		return
	}
	if localbuild.Forward() {
		return
	}
	// A press can start the app without its window, so this is set before Run.
	widget.OnAction(state.HandleLivePress)
	nsgo.Run(frame.Main(Root), nsgo.WindowSize(1280, 820), nsgo.WindowMaximized(), nsgo.WindowTitleBar(core.TitleBarHidden, 0), nsgo.LaunchFiles(frame.LaunchProjectPaths))
}
