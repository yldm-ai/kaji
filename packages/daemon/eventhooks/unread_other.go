//go:build !linux && !js

package eventhooks

import "os"

// Unread is always 0: only Linux tells the writer of a pipe what is still in it.
func Unread(*os.File) int { return 0 }
