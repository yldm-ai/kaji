//go:build js || ios || android

package main

import "github.com/yldm-ai/kaji/apps/internal/state"

func appUpdates() state.AppUpdater { return nil }
func watchUpdate([]string) bool    { return false }
func startUpdated() bool           { return false }
