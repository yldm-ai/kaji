//go:build !js && !ios && !android

package localdaemon

import (
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// The OS releases a product's lock even when the process crashes. Hold clients.lock across discovery and shutdown so the last client decides whether to stop the daemon.
type clients struct {
	home, other string
	own         *config.InstanceLock
}

func joinClients(home string, studio bool) *clients {
	own, other := "desktop.lock", "studio.lock"
	if studio {
		own, other = other, own
	}
	lock, _ := config.LockFile(filepath.Join(home, own), 0)
	return &clients{home: home, own: lock, other: filepath.Join(home, other)}
}

func (c *clients) otherActive() bool {
	// If another instance has our lock or the directory cannot be locked, leave the daemon running.
	if c.own == nil {
		return true
	}
	lock, err := config.LockFile(c.other, 0)
	if err != nil {
		return true
	}
	lock.Release()
	return false
}
