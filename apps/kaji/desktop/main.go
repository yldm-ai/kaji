// Command desktop is Kaji Desktop, the client in the shape of an editor. Kaji Studio, the client with the 3D world, is the package above.
package main

import (
	_ "embed"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/frame"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/ide"
	_ "github.com/yldm-ai/kaji/apps/kaji/locales"
)

//go:embed nsgo.yaml
var projectConfig []byte

func Root(cx *core.Scope) core.Node {
	return ide.RootWithOptions(cx, frame.LaunchOptions(projectConfig, ""))
}

func main() {
	nsgo.Run(frame.Main(Root), nsgo.WindowSize(1360, 860), nsgo.WindowTitleBar(core.TitleBarHidden, 0), nsgo.LaunchFiles(frame.LaunchProjectPaths))
}
