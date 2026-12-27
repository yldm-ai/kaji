//go:build !linux || android

package main

// runCommand does nothing: elsewhere the app is not on PATH.
func runCommand([]string) bool { return false }
