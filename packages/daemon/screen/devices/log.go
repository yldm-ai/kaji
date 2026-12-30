//go:build !js

package devices

import (
	"cmp"
	"os"
	"path/filepath"
	"time"
)

const (
	// maxLog is how large the output of a device may grow.
	maxLog  = 4 << 20
	trimLog = time.Minute
)

// logs is the folder with the output of the emulators. They outlive the daemon, so each writes to a file rather than a pipe, for days and with nobody who reads it once the device is up.
type logs string

func logsIn(home string) logs {
	return logs(filepath.Join(cmp.Or(home, os.TempDir()), "device-logs"))
}

// open starts the output of a device anew. It stays when the device ends, since a start that fails because the device runs already has the same file. The device appends, so that it goes on at the beginning after a trim.
func (l logs) open(device string) (*os.File, error) {
	if err := os.MkdirAll(string(l), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(string(l), device+".log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o600)
}

// trim empties each output that is too large.
func (l logs) trim() {
	files, _ := os.ReadDir(string(l))
	for _, f := range files {
		if info, err := f.Info(); err == nil && info.Mode().IsRegular() && info.Size() > maxLog {
			_ = os.Truncate(filepath.Join(string(l), f.Name()), 0)
		}
	}
}

// trimUntil trims now and then until a device ended.
func (l logs) trimUntil(ended <-chan struct{}) {
	tick := time.NewTicker(trimLog)
	defer tick.Stop()
	for {
		select {
		case <-ended:
			return
		case <-tick.C:
			l.trim()
		}
	}
}
