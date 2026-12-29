//go:build !js && !darwin

package server

import (
	"math"

	"github.com/fsnotify/fsnotify"
)

const treeWatcherMaxFolders = math.MaxInt

// newTreeWatcher returns nil: fsnotify is all there is on this system.
func newTreeWatcher() (folderWatcher, <-chan fsnotify.Event, <-chan error) { return nil, nil, nil }
