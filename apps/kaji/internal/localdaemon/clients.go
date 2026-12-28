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

// clientLocks names the locks of this product and of the other one in the home they share.
func clientLocks(studio bool) (own, other string) {
	if studio {
		return "studio.lock", "desktop.lock"
	}
	return "desktop.lock", "studio.lock"
}

func joinClients(home string, studio bool) *clients {
	own, other := clientLocks(studio)
	lock, _ := config.LockFile(filepath.Join(home, own), 0)
	return &clients{home: home, own: lock, other: filepath.Join(home, other)}
}

func (c *clients) otherActive() bool {
	if c == nil {
		return false
	}
	lock, err := config.LockFile(c.other, 0)
	if err != nil {
		return true
	}
	lock.Release()
	return false
}
