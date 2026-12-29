package hub

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func savedHost(t *testing.T) (*store.Store, *LinkManager, protocol.ConnectedHost) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h, err := st.SaveConnectedHost(protocol.ConnectedHost{ID: "host-a", Name: "Studio", URL: "ws://127.0.0.1:1/ws", AuthToken: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	m := NewLinkManager(st, "local", nil)
	t.Cleanup(m.Close)
	return st, m, h
}

// A Sync that read the hosts before one was removed, and is still busy, must not bring back its link.
func TestSyncDoesNotBringBackARemovedHost(t *testing.T) {
	st, m, h := savedHost(t)
	asked, answer := make(chan struct{}), make(chan struct{})
	var once sync.Once
	m.SetStanding(func(protocol.ConnectedHost) bool {
		once.Do(func() {
			close(asked)
			<-answer
		})
		return true
	})
	var wg sync.WaitGroup
	wg.Go(m.Sync)
	<-asked
	if err := st.DeleteConnectedHost(h.ID); err != nil {
		t.Fatal(err)
	}
	removed := make(chan struct{})
	wg.Go(func() {
		defer close(removed)
		m.Sync()
	})
	select {
	case <-removed:
	case <-time.After(200 * time.Millisecond):
	}
	close(answer)
	wg.Wait()
	m.mu.Lock()
	links := len(m.links)
	m.mu.Unlock()
	if links != 0 {
		t.Errorf("%d links are left to a host that was removed", links)
	}
}

// Whoever reads the saved hosts first must not write the index last, or a removed host is found, and dialed, again.
func TestARemovedHostIsNotFound(t *testing.T) {
	st, m, h := savedHost(t)
	m.SetStanding(func(protocol.ConnectedHost) bool { return false })
	for i := range 3000 {
		if _, err := st.SaveConnectedHost(h); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(m.Sync)
		}
		if err := st.DeleteConnectedHost(h.ID); err != nil {
			t.Fatal(err)
		}
		m.Sync()
		wg.Wait()
		if _, ok := m.Resolve(h.ID); ok {
			t.Fatalf("round %d: the removed host is still found", i)
		}
	}
}

// A host that kept its link and no longer does, as when another computer takes over, loses it once nobody uses it.
func TestAStandingLinkThatBecomesTemporaryEnds(t *testing.T) {
	_, m, h := savedHost(t)
	before := linkIdle
	linkIdle = 100 * time.Millisecond
	t.Cleanup(func() { linkIdle = before })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	l := &hostLink{cfg: h, cancel: cancel, status: LinkConnecting, used: time.Now(), settled: make(chan struct{})}
	m.mu.Lock()
	m.links[h.ID] = l
	m.mu.Unlock()
	ended := make(chan bool, 1)
	go func() { ended <- m.serve(ctx, l, make(chan struct{})) }()
	// The link is in use for a while before it is no longer a standing one.
	time.Sleep(50 * time.Millisecond)
	m.SetStanding(func(protocol.ConnectedHost) bool { return false })
	m.Sync()
	select {
	case done := <-ended:
		if !done {
			t.Fatal("the link counts as lost, so it would be opened again")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the link stays open although nobody uses it")
	}
}
