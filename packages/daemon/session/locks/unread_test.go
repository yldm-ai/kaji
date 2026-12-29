//go:build !js

package locks

import (
	"errors"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Locks that cannot be read when the daemon starts are not free: nobody gets one until it is known who holds it.
func TestLocksThatCannotBeReadAreNotFree(t *testing.T) {
	r := newRig("a", "b")
	tb := r.table(t)
	acquire(t, tb, protocol.SessionLockRequest{SessionID: "a"})
	tb.Close()

	broken := true
	deps := tb.deps
	load := deps.Load
	deps.Load = func() (map[string][]byte, error) {
		if broken {
			return nil, errors.New("disk I/O error")
		}
		return load()
	}
	tb = New(deps)
	t.Cleanup(tb.Close)
	if err := tb.Start(); err == nil {
		t.Fatal("the start hides that the locks cannot be read")
	}
	if res, err := tb.Acquire(t.Context(), protocol.SessionLockRequest{SessionID: "b"}); err == nil {
		t.Errorf("b got %+v while nobody knows who holds the lock", res)
	}
	broken = false
	if res := acquire(t, tb, protocol.SessionLockRequest{SessionID: "b"}); res.Acquired || res.Position != 1 || holderOf(tb, "app") != "a" {
		t.Errorf("once they can be read: %+v, held by %q", res, holderOf(tb, "app"))
	}
}
