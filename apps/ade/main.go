package main

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/internal/content/office"
	"github.com/yldm-ai/kaji/apps/internal/localbuild"
	_ "github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/applog"
	"github.com/yldm-ai/kaji/apps/internal/system/errtrack"
	"github.com/yldm-ai/kaji/apps/internal/system/uiserver"
	ade "github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

//go:embed nsgo.yaml
var projectConfig []byte

func Root(cx *core.Scope) core.Node {
	opts := state.BootOptions{DaemonURL: os.Getenv("KAJI_DAEMON_URL"), AutoStartLocal: true, LocalRevision: developmentRevision}
	// Kaji and Kaji Studio are signed with one key.
	opts.StudioKey, _ = backendrelease.Key(projectConfig)
	if !core.App().Development && developmentRevision == "" {
		opts.BackendKey = opts.StudioKey
		opts.AppUpdates = appUpdates()
	}
	if opts.DaemonURL == "" {
		server, session := os.Getenv("KAJI_RESTART_SERVER"), os.Getenv("KAJI_RESTART_SESSION")
		_ = os.Unsetenv("KAJI_RESTART_SERVER")
		_ = os.Unsetenv("KAJI_RESTART_SESSION")
		if server != "" && session != "" {
			opts.LaunchSession = &state.SessionDeepLink{ServerID: server, SessionID: session}
			opts.SkipFirstRun = true
		}
	}
	if developmentRevision != "" && opts.DaemonURL != "" {
		server, session := os.Getenv("KAJI_LAB_SERVER"), os.Getenv("KAJI_LAB_SESSION")
		if server != "" && session != "" {
			opts.LaunchSession = &state.SessionDeepLink{ServerID: server, SessionID: session}
			opts.SkipFirstRun = true
		}
	}
	return ade.RootWithOptions(cx, ade.ADE, opts)
}

var developmentRevision string

func main() {
	if sshtunnel.AnswerSSH() || office.AnswerFormulas() {
		return
	}
	if developmentRevision != "" && len(os.Args) == 2 && os.Args[1] == "--kaji-development-probe" {
		if os.Getenv("KAJI_DESKTOP_PROBE") == "1" && (core.App().ID != "dev.yldm.kaji" || core.App().Name != "Kaji") {
			fmt.Fprint(os.Stderr, "unexpected desktop application identity")
			return
		}
		fmt.Printf("%s %d", developmentRevision, protocol.ProtocolVersion)
		return
	}
	if runCommand(os.Args[1:]) || watchUpdate(os.Args[1:]) || localbuild.Forward() || startUpdated() {
		return
	}
	nsgo.Run(appMain(Root), nsgo.WindowSize(1280, 820), nsgo.WindowMaximized(), nsgo.WindowTitleBar(core.TitleBarHidden, ade.ADE.TitleBarHeight), nsgo.WindowConstraints(ade.ADE.Limits), nsgo.LaunchFiles(launchProjectPaths))
}

// The saved regular frame is the restore target of the maximized main window.
func appMain(view func(cx *core.Scope) core.Node) func(app *core.Scope) {
	return func(app *core.Scope) {
		applog.Start()
		errtrack.Start(app)
		uiserver.Start(app)
		desktop.SetMainWindowFrame(app, state.SavedWindowFrame(app))
		nsgo.SetMainView(app, view)
	}
}

// launchProjectPaths picks the folders a Windows or Linux launch asks to open, as Paseo's open-project routing does: existing paths given positionally, or the one after --open-project. They arrive at desktop.OnOpenFiles, also when a second launch hands them to the running app.
func launchProjectPaths(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--open-project" && i+1 < len(args) {
			i++
			arg = args[i]
		} else if strings.HasPrefix(arg, "-") {
			continue
		}
		abs, err := filepath.Abs(arg)
		if err != nil {
			continue
		}
		if _, err := os.Stat(abs); err == nil {
			out = append(out, abs)
		}
	}
	return out
}
