//go:build !js && !ios && !android

// Package applog keeps what a desktop app reports about itself in a file. Started from the Dock or a menu, it has no terminal that would show it.
package applog

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/daemon/config"
)

const (
	// name is the log's file in the Kaji home, beside daemon.log.
	name = "app.log"
	// maxBytes is the size at which it moves to app.log.1.
	maxBytes = 2 << 20
)

// Start has slog and log write to the file of the app's home as well as to the terminal. Without a file they go on as before.
func Start() {
	home, err := config.ResolveHomeDir("")
	if err != nil {
		return
	}
	f, err := open(home)
	if err != nil {
		slog.Warn("Kaji keeps no log of the app", "err", err)
		return
	}
	slog.SetDefault(logger(f))
	slog.Info("Kaji started", "version", core.App().Version, "pid", os.Getpid())
}

func open(home string) (io.Writer, error) {
	return config.OpenLogFile(filepath.Join(home, name), maxBytes)
}

// logger writes to file first: a Windows app has no terminal, and MultiWriter stops at the first writer that fails.
func logger(file io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(io.MultiWriter(file, os.Stderr), nil))
}
