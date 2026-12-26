package frame

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/errtrack"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uiserver"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
)

// LaunchOptions is how the environment asks an executable to start. projectConfig is its nsgo.yaml, and revision the commit of a build beside the installed app, "" for none.
func LaunchOptions(projectConfig []byte, revision string) state.BootOptions {
	opts := state.BootOptions{DaemonURL: os.Getenv("KAJI_DAEMON_URL"), AutoStartLocal: true, LocalRevision: revision}
	if !core.App().Development && revision == "" {
		opts.BackendKey, _ = backendrelease.Key(projectConfig)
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
	if revision != "" && opts.DaemonURL != "" {
		server, session := os.Getenv("KAJI_LAB_SERVER"), os.Getenv("KAJI_LAB_SESSION")
		if server != "" && session != "" {
			opts.LaunchSession = &state.SessionDeepLink{ServerID: server, SessionID: session}
			opts.SkipFirstRun = true
		}
	}
	return opts
}

// Main starts an app whose main window shows view. The saved regular frame is what the main window restores to.
func Main(view func(cx *core.Scope) core.Node) func(app *core.Scope) {
	return func(app *core.Scope) {
		errtrack.Start(app)
		uiserver.Start(app)
		desktop.SetMainWindowFrame(app, state.SavedWindowFrame(app))
		nsgo.SetMainView(app, view)
	}
}

// LaunchProjectPaths picks the folders a Windows or Linux launch asks to open, as Paseo's open-project routing does: existing paths given positionally, or the one after --open-project. They arrive at desktop.OnOpenFiles, also when a second launch hands them to the running app.
func LaunchProjectPaths(args []string) []string {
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
