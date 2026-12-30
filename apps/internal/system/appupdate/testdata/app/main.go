//go:build !js && !ios && !android

// Command app is the app that TestAMacGoesBack updates. It starts as Kaji does and writes what it did to a log.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/system/appupdate"
)

// Set with -ldflags. does is "work" or "crash".
var version, does, home, log string

func note(format string, args ...any) {
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, format+"\n", args...)
}

func main() {
	if appupdate.RunWatcher(os.Args[1:]) {
		return
	}
	app := appupdate.Running(home, "ai.yldm.kaji.updatetest", version)
	if app == nil {
		note("%s has no updates", version)
		return
	}
	note("start %s", version)
	if app.Started(version) {
		return
	}
	if does == "crash" {
		os.Exit(2)
	}
	if err := app.Confirm(); err != nil {
		note("confirm: %v", err)
	}
	// An update to the next version is there, as after a download.
	if len(os.Args) == 3 && os.Args[1] == "update" {
		if err := app.Prepare(os.Args[2]); err != nil {
			note("prepare: %v", err)
		}
		if err := app.Watch(); err != nil {
			note("watch: %v", err)
		}
		note("quit %s", version)
		return
	}
	time.Sleep(time.Minute)
}
