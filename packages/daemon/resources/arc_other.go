//go:build !linux && !js

package resources

func reclaimableARC() uint64 { return 0 }
