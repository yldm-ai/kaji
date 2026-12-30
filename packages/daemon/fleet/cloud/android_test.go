//go:build !js

package cloud

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// androidRuns counts how often the node was asked to install Tinydroid and adb.
func androidRuns(w *world) (runs int) {
	w.set(func() {
		for _, s := range w.scripts {
			if strings.HasSuffix(s, " install android </dev/null\n") {
				runs++
			}
		}
	})
	return runs
}

func TestNodesGetTinydroid(t *testing.T) {
	t.Run("once, before the node is ready", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			order(t, m, protocol.CloudNodeSpec{Image: "base"}, "")
			pass(time.Second)
			onlyNode(t, m, protocol.CloudNodeReady)
			if runs := androidRuns(w); runs != 1 {
				t.Fatalf("installed %d times", runs)
			}
			pass(5 * checkInterval)
			if runs := androidRuns(w); runs != 1 {
				t.Fatalf("installed %d times", runs)
			}
		})
	})
	t.Run("a node that exists already", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			order(t, m, protocol.CloudNodeSpec{Image: "base"}, "")
			pass(time.Second)
			n := m.byHost(onlyNode(t, m, protocol.CloudNodeReady).HostID)
			// It comes from a daemon with another script, or with none.
			m.mu.Lock()
			n.rec.Android = ""
			m.mu.Unlock()
			pass(2 * checkInterval)
			if runs := androidRuns(w); runs != 2 || m.record(n).Android != androidRevision() {
				t.Fatalf("installed %d times, record %q", runs, m.record(n).Android)
			}
		})
	})
	t.Run("not on plain Ubuntu", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			order(t, m, protocol.CloudNodeSpec{Image: protocol.CloudStockImage}, "")
			pass(5 * checkInterval)
			onlyNode(t, m, protocol.CloudNodeReady)
			if runs := androidRuns(w); runs != 0 {
				t.Fatalf("installed %d times", runs)
			}
		})
	})
	t.Run("a failure costs no node and is tried again", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { w.androidErr = errors.New("no such release") })
			order(t, m, protocol.CloudNodeSpec{Image: "base"}, "")
			pass(5 * checkInterval)
			onlyNode(t, m, protocol.CloudNodeReady)
			if runs := androidRuns(w); runs != 1 {
				t.Fatalf("tried %d times within minutes", runs)
			}
			w.set(func() { w.androidErr, w.activity = nil, protocol.CloudActivity{Working: []string{"1 running session"}} })
			pass(androidRetry + checkInterval)
			if n := m.byHost(onlyNode(t, m, protocol.CloudNodeReady).HostID); androidRuns(w) != 2 || m.record(n).Android != androidRevision() {
				t.Fatalf("tried %d times, record %q", androidRuns(w), m.record(n).Android)
			}
		})
	})
}
