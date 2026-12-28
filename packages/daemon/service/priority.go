//go:build !js && !ios && !android

package service

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// RaisePriority adds the process type to the launchd definition that an earlier Kaji installed for the daemon of home. An update replaces the daemon in its process and launchd reads the definition only when it loads the service, so this holds from the next login on, or from the next `kaji daemon service install`.
func RaisePriority(home string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := FilePath("darwin", userHome)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	raised := withProcessType(string(b))
	if raised == string(b) || definedHome("darwin", b) != filepath.Clean(home) {
		return nil
	}
	return config.WriteFileAtomic(path, []byte(raised), 0o644)
}

// withProcessType returns the definition plist with the process type that RenderPlist writes. One that names a type, or that RenderPlist did not write, stays as it is.
func withProcessType(plist string) string {
	if strings.Contains(plist, "<key>ProcessType</key>") {
		return plist
	}
	return strings.Replace(plist, "\n"+plistRunAtLoad+"\n", "\n"+plistProcessType+plistRunAtLoad+"\n", 1)
}
