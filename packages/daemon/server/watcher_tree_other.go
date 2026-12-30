//go:build !js && !darwin

package server

import "math"

const treeWatcherMaxFolders = math.MaxInt

// newTreeWatcher is nil: fsnotify is all there is on this system.
var newTreeWatcher betterWatcher
