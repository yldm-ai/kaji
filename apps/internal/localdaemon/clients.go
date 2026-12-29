//go:build !js && !ios && !android

package localdaemon

import (
	"path/filepath"
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// The OS releases a client's lock even when the process crashes. Hold clients.lock across discovery and shutdown so the last client decides whether to stop the daemon.
type clients struct {
	home, name string // name is the client's own lock in home (lockName)
	own        *config.InstanceLock
}

// firstLocks are the locks of the two clients that came before the others. Their releases look for each other's by these names, so they keep them.
var firstLocks = []string{"desktop.lock", "studio.lock"}

// lockName is the lock that client holds in the home it shares with the others, "" being Kaji Desktop.
func lockName(client string) string {
	if client == "" {
		return firstLocks[0]
	}
	if name := client + ".lock"; slices.Contains(firstLocks, name) {
		return name
	}
	return "client-" + client + ".lock"
}

func joinClients(home, client string) *clients {
	c := &clients{home: home, name: lockName(client)}
	c.own, _ = config.LockFile(filepath.Join(home, c.name), 0)
	return c
}

// otherActive reports whether another client uses the daemon of the home.
func (c *clients) otherActive() bool {
	if c == nil {
		return false
	}
	locks, _ := filepath.Glob(filepath.Join(c.home, "client-*.lock"))
	for _, name := range firstLocks {
		locks = append(locks, filepath.Join(c.home, name))
	}
	for _, path := range locks {
		if filepath.Base(path) == c.name {
			continue
		}
		lock, err := config.LockFile(path, 0)
		if err != nil {
			return true
		}
		lock.Release()
	}
	return false
}
