package server

import (
	"log/slog"

	"github.com/fsnotify/fsnotify"
	"github.com/yldm-ai/kaji/packages/daemon/internal/fsevents"
)

// treeWatcherMaxFolders bounds the memory that a workspace such as a whole home folder takes. The files in the folders do not count.
const treeWatcherMaxFolders = 20000

// newTreeWatcher watches with FSEvents, for which no file is opened, or returns nil while its events come late.
func newTreeWatcher(again bool) (folderWatcher, <-chan fsnotify.Event, <-chan error) {
	prompt := fsevents.Prompt
	if again {
		prompt = fsevents.Try
	}
	if !prompt() {
		if !again {
			slog.Warn("FSEvents answers late; every file of a watched folder is opened until it is in time")
		}
		return nil, nil, nil
	}
	w, err := fsevents.New()
	if err != nil {
		return nil, nil, nil
	}
	if again {
		slog.Info("FSEvents answers in time; the workspaces are watched with it from now on")
	}
	return w, w.Events, w.Errors
}
