//go:build !linux && !darwin && !js

package eventhooks

import "os"

// Unread is always 0: only Linux and macOS tell the writer of a pipe what is still in it.
func Unread(*os.File) int { return 0 }
