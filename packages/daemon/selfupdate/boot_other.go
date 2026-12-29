//go:build !darwin && !linux && !js

package selfupdate

// bootID is not known here.
func bootID() string { return "" }
