//go:build !js

// Package localeenv gives a daemon that was not started from a terminal a character set.
package localeenv

import (
	"os"
	"runtime"
)

// Complete sets LANG to a UTF-8 locale when this process has none, which everything it starts inherits. launchd, systemd and the Finder set no locale. Shells then take every byte of a Chinese character for a key of its own, and programs write question marks.
// Note: LANG is the weakest of the three variables, so whatever a shell profile sets still counts, see .agents/notes/implemented/bug-fix/2026-12-28-the-daemon-has-a-locale.md.
func Complete() error {
	if runtime.GOOS == "windows" || os.Getenv("LC_ALL")+os.Getenv("LC_CTYPE")+os.Getenv("LANG") != "" {
		return nil
	}
	// macOS has had this one always, Linux systems need not have any but the other.
	if runtime.GOOS == "darwin" {
		return os.Setenv("LANG", "en_US.UTF-8")
	}
	return os.Setenv("LANG", "C.UTF-8")
}
