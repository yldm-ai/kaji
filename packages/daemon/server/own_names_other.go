//go:build !darwin && !js

package server

// announcedName is the host name on these systems, which os.Hostname has.
func announcedName() string { return "" }
