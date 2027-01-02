//go:build !js && !ios && !android && !linux

package service

// KeepOnline does nothing here. launchd gives the daemon the priority of an app (RaisePriority), and neither macOS nor Windows lets a program reserve memory.
func KeepOnline(string) error { return nil }

// ReserveHint is empty where root has nothing to add.
func ReserveHint() string { return "" }
