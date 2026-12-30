//go:build !darwin && !js

package gitbin

// A git that is there works.
func usable(string) bool { return true }
