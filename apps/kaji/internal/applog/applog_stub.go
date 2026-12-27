//go:build js || ios || android

// Package applog keeps what a desktop app reports about itself in a file.
package applog

// Start does nothing: a browser and a phone have logs of their own.
func Start() {}
