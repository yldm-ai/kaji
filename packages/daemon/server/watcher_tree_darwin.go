package server

import (
	"log/slog"

	"github.com/fsnotify/fsnotify"
	"github.com/yldm-ai/kaji/packages/daemon/internal/fsevents"
)

// treeWatcherMaxFolders bounds the memory that a workspace such as a whole home folder takes. The files in the folders do not count.
const treeWatcherMaxFolders = 20000

// newTreeWatcher watches with FSEvents, for which no file is opened, or returns nil on a computer where its events come late.
func newTreeWatcher() (folderWatcher, <-chan fsnotify.Event, <-chan error) {
	if !fsevents.Prompt() {
		slog.Warn("FSEvents answers late; every file of a watched folder is opened instead")
		return nil, nil, nil
	}
	w, err := fsevents.New()
	if err != nil {
		return nil, nil, nil
	}
	return w, w.Events, w.Errors
}
