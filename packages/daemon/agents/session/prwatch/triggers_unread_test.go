//go:build !js

package prwatch

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A state that cannot be read when the daemon starts is no fresh trigger: what changed while the daemon was down still fires once it can be read.
func TestTriggerKeepsAStateThatCouldNotBeRead(t *testing.T) {
	forge := &fakeForge{snap: openPR()}
	mem := &memTriggerStore{data: map[string][]byte{}}
	fired := &firedLog{}
	tr, _ := newTestTriggers(t, forge, mem, fired)
	tr.Set("sched-any", prURL, protocol.PRChangeAny)
	waitFor(t, "baseline", func() bool { b, ok, _ := mem.load("sched-any"); return ok && containsBaselined(b) })
	tr.Close()
	before, _, _ := mem.load("sched-any")
	forge.set(func(s *protocol.ChangeRequestSnapshot) { s.ChecksState = "passed" })

	poller := git.NewChangeRequestPoller()
	poller.Interval, poller.Tick = 20*time.Millisecond, 5*time.Millisecond
	poller.Start()
	t.Cleanup(poller.Stop)
	var broken atomic.Bool
	broken.Store(true)
	load := func(id string) ([]byte, bool, error) {
		if broken.Load() {
			return nil, false, errors.New("disk I/O error")
		}
		return mem.load(id)
	}
	tr2 := NewTriggers(TriggerDeps{Poller: poller, Read: forge.read, Load: load, Save: mem.save, Delete: mem.del, Fire: fired.add})
	t.Cleanup(tr2.Close)
	tr2.Set("sched-any", prURL, protocol.PRChangeAny)
	time.Sleep(100 * time.Millisecond)
	if now, _, _ := mem.load("sched-any"); string(now) != string(before) {
		t.Fatalf("the stored state was replaced: %s", now)
	}
	broken.Store(false)
	waitFor(t, "the change from before the start", func() bool { return len(fired.list()) == 1 })
	if ev := fired.list()[0]; ev.Action != protocol.PRChangeCI {
		t.Fatalf("event: %+v", ev)
	}
}
