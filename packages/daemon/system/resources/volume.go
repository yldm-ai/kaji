//go:build !js

package resources

// SameVolume reports whether two paths are on one filesystem; false when that cannot be read.
func SameVolume(a, b string) bool {
	x, err := volumeID(a)
	if err != nil {
		return false
	}
	y, err := volumeID(b)
	return err == nil && x == y
}
