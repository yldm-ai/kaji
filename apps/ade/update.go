//go:build !js && !ios && !android

package main

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/appupdate"
)

func runningApp() *appupdate.App {
	if core.App().Development || developmentRevision != "" {
		return nil
	}
	return appupdate.Running("", core.App().ID, core.App().Version)
}

// appUpdates installs updates of the app by itself, where a version that does not work can go back.
func appUpdates() state.AppUpdater {
	if app := runningApp(); app != nil {
		return app
	}
	return nil
}

// watchUpdate runs this program as the watcher of an update, from the copy of the version before it.
func watchUpdate(args []string) bool { return appupdate.RunWatcher(args) }

// startUpdated notes the start of a new version. It reports true when that version never worked, so that this start has to make room for the one before.
func startUpdated() bool {
	app := runningApp()
	return app != nil && app.Started(app.Version)
}
