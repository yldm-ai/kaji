//go:build !js

package session

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Of two saves at the same moment the first can be announced last. Whoever listens must end with the second.
func TestListenersEndWithTheLastSave(t *testing.T) {
	_, _, mgr, id := newLaterTest(t)
	held, release := make(chan struct{}), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(release) })
	defer letGo()
	var began atomic.Bool
	var mu sync.Mutex
	var heard []int
	t.Cleanup(mgr.Subscribe("order-test", Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) {
		// The announcement of the first save is held on its way, as when its goroutine loses the processor there.
		if began.CompareAndSwap(false, true) {
			close(held)
			<-release
		}
		mu.Lock()
		heard = append(heard, len(a.LaterMessages))
		mu.Unlock()
	}}))
	add := func(text string) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := mgr.AddLater(protocol.LaterAddRequest{SessionID: id, Text: text, SendAt: time.Now().Add(time.Hour)})
			done <- err
		}()
		return done
	}
	first := add("one")
	<-held
	if err := <-add("two"); err != nil {
		t.Fatal(err)
	}
	letGo()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(heard) != 2 || heard[1] != 2 {
		t.Fatalf("the listener heard of %v waiting messages, want 1 and then 2", heard)
	}
}

func TestUpdateOrder(t *testing.T) {
	var o updateOrder
	var got []string
	send := func(name string) func() { return func() { got = append(got, name) } }
	o.update("a", 5, func() {
		got = append(got, "5")
		// A listener that changes the session is heard after everybody heard of the change before.
		o.update("a", 6, send("6"))
		got = append(got, "5 done")
	})
	o.update("a", 4, send("older"))
	o.update("a", 6, send("6 unsaved"))
	o.update("b", 1, send("other session"))
	o.remove("a", send("deleted"))
	o.update("a", 7, send("after the deletion"))
	o.created("a")
	o.update("a", 8, send("created again"))
	want := []string{"5", "5 done", "6", "6 unsaved", "other session", "deleted", "created again"}
	if len(got) != len(want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sent %q, want %q", got, want)
		}
	}
}

// What a listener that panicked left waiting is older than the next update and goes out ahead of it.
func TestUpdateOrderAfterAPanic(t *testing.T) {
	var o updateOrder
	var heard []int
	hear := func(n int) func() { return func() { heard = append(heard, n) } }
	func() {
		defer func() { _ = recover() }()
		o.update("a", 1, func() {
			o.update("a", 2, hear(2))
			panic("listener")
		})
	}()
	o.update("a", 3, hear(3))
	if !slices.Equal(heard, []int{2, 3}) {
		t.Fatalf("heard %v, want [2 3]", heard)
	}
}
