package client

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Road is one way to a daemon.
type Road struct {
	Name string
	Dial func(context.Context) (relay.Transport, error)
}

// SealedRoad reaches the daemon with key at a URL of protocol.SealedURL. It fails when another computer answers there, which learns neither the credential nor what was to be sent.
func SealedRoad(sealedURL, key string) Road {
	return Road{Name: sealedURL, Dial: func(ctx context.Context) (relay.Transport, error) {
		if _, err := relay.DecodeKeyBase64(key); err != nil {
			return nil, err
		}
		return dialWebSocket(ctx, sealedURL, key, directDialOptions())
	}}
}

// SealedRoads are the roads to the addresses of a pairing offer or of the server info.
func SealedRoads(addresses, key string) []Road {
	var out []Road
	for _, u := range protocol.SealedURLs(addresses) {
		out = append(out, SealedRoad(u, key))
	}
	return out
}

// roadHeadStart is how long a road has to itself before the next is tried beside it. At an address of another network often nobody answers at all, and a road that works is there within a fraction of this.
const roadHeadStart = 400 * time.Millisecond

// Roads tries the ways to one daemon and remembers which one worked, so that the next connection takes it first.
type Roads struct {
	mu   sync.Mutex
	last string
}

// Last names the road that worked last, or "".
func (r *Roads) Last() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// Dial tries roads in turn, the one that worked last before the others, and returns the first connection. The next road starts when one fails or takes longer than roadHeadStart, and does not stop those before it.
func (r *Roads) Dial(ctx context.Context, roads []Road) (relay.Transport, error) {
	last := r.Last()
	roads = slices.Clone(roads)
	slices.SortStableFunc(roads, func(a, b Road) int {
		switch {
		case a.Name == b.Name || a.Name != last && b.Name != last:
			return 0
		case a.Name == last:
			return -1
		}
		return 1
	})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		at        int
		transport relay.Transport
		err       error
	}
	results := make(chan result, len(roads))
	started, pending := 0, 0
	start := func() {
		at := started
		started++
		pending++
		go func() {
			t, err := roads[at].Dial(ctx)
			results <- result{at, t, err}
		}()
	}
	// Whoever comes second is not needed.
	abandon := func(n int) {
		for range n {
			if res := <-results; res.transport != nil {
				_ = res.transport.Close(websocket.StatusNormalClosure, "another connection was faster")
			}
		}
	}
	errs := make([]error, len(roads))
	next := time.NewTimer(roadHeadStart)
	defer next.Stop()
	for started < len(roads) || pending > 0 {
		if pending == 0 {
			start()
			next.Reset(roadHeadStart)
		}
		select {
		case res := <-results:
			pending--
			if res.err == nil {
				r.mu.Lock()
				r.last = roads[res.at].Name
				r.mu.Unlock()
				go abandon(pending)
				return res.transport, nil
			}
			errs[res.at] = res.err
			if started < len(roads) && ctx.Err() == nil {
				start()
				next.Reset(roadHeadStart)
			}
		case <-next.C:
			if started < len(roads) {
				start()
				next.Reset(roadHeadStart)
			}
		case <-ctx.Done():
			go abandon(pending)
			return nil, errors.Join(append(errs, ctx.Err())...)
		}
	}
	if len(roads) == 0 {
		return nil, errors.New("there is no address to connect to")
	}
	return nil, errors.Join(errs...)
}
