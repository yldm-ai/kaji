//go:build !darwin && !linux && !js

package selfupdate

// BootID is not known here.
func BootID() string { return "" }
