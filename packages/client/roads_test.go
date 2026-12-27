//go:build !js

package client

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/relay"
)

type roadEnd struct {
	relay.Transport
	closed chan struct{}
}

func (e roadEnd) Close(websocket.StatusCode, string) error { close(e.closed); return nil }

func TestRoadsTakeTheOneThatWorks(t *testing.T) {
	var tried atomic.Int32
	silent := func(name string) Road {
		return Road{Name: name, Dial: func(ctx context.Context) (relay.Transport, error) {
			tried.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		}}
	}
	end := roadEnd{closed: make(chan struct{})}
	works := Road{Name: "works", Dial: func(context.Context) (relay.Transport, error) { return end, nil }}
	refuses := Road{Name: "refuses", Dial: func(context.Context) (relay.Transport, error) { return nil, errors.New("another computer answered") }}

	var r Roads
	got, err := r.Dial(t.Context(), []Road{silent("home"), refuses, works})
	if err != nil || got != relay.Transport(end) || r.Last() != "works" {
		t.Fatalf("got %v, %v, last %q", got, err, r.Last())
	}
	// The next connection takes the same road at once, without the one nobody answers on.
	tried.Store(0)
	begin := time.Now()
	if _, err := r.Dial(t.Context(), []Road{silent("home"), refuses, works}); err != nil || tried.Load() != 0 || time.Since(begin) > roadHeadStart {
		t.Fatalf("took %v, %d others tried, %v", time.Since(begin), tried.Load(), err)
	}

	if _, err := r.Dial(t.Context(), []Road{refuses, refuses}); err == nil || !strings.Contains(err.Error(), "another computer") {
		t.Fatalf("no road: %v", err)
	}
	if _, err := r.Dial(t.Context(), nil); err == nil {
		t.Fatal("connected without an address")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := r.Dial(ctx, []Road{silent("home")}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("at the end of the time: %v", err)
	}
}

// Of two connections one is used, and the other is closed.
func TestRoadsCloseTheSlowerConnection(t *testing.T) {
	late := roadEnd{closed: make(chan struct{})}
	release := make(chan struct{})
	var r Roads
	got, err := r.Dial(t.Context(), []Road{
		{Name: "slow", Dial: func(context.Context) (relay.Transport, error) { <-release; return late, nil }},
		{Name: "fast", Dial: func(context.Context) (relay.Transport, error) { return roadEnd{closed: make(chan struct{})}, nil }},
	})
	if err != nil || got == nil || r.Last() != "fast" {
		t.Fatalf("got %v, %v, last %q", got, err, r.Last())
	}
	close(release)
	select {
	case <-late.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the slower connection stays open")
	}
}
