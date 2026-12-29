//go:build !js && !ios && !android

package localdaemon

import (
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// logTailBytes is how far back Logs reads at most.
const logTailBytes = 1 << 20

// Logs returns the last lines of the log that the daemon of homeDir keeps, which needs no running daemon, and where it is.
func Logs(homeDir string, lines int) (path string, tail []string, err error) {
	home, err := config.ResolveHomeDir(homeDir)
	if err != nil {
		return "", nil, err
	}
	path = filepath.Join(home, config.DaemonLogName)
	tail, err = config.TailFile(path, lines, logTailBytes)
	return path, tail, err
}
