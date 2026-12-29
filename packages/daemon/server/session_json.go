//go:build !js

package server

import (
	"sync"
	"time"

	jsonv1 "github.com/go-json-experiment/json/v1"
)

// wireJSONOpts preserves exact encoding/json v1 wire compatibility (HTML/JS escaping,
// nil slices/maps as null, deterministic map key ordering, case-insensitive unmarshaling,
// and native omitzero support) while running on the go-json-experiment/json v2 engine.
var wireJSONOpts = jsonv1.DefaultOptionsV1()

// writeWatchdog enforces a per-frame write deadline using a reusable timer
// while keeping the connection's stdlib *context.cancelCtx on coder/websocket's
// zero-goroutine context.AfterFunc fast path.
type writeWatchdog struct {
	cancel func()
	mu     sync.Mutex
	timer  *time.Timer
	gen    uint64
	armed  bool
}

func newWriteWatchdog(cancel func()) *writeWatchdog {
	return &writeWatchdog{cancel: cancel}
}

func (w *writeWatchdog) arm(d time.Duration) {
	w.mu.Lock()
	w.armed = true
	if w.timer == nil {
		w.gen++
		myGen := w.gen
		w.timer = time.AfterFunc(d, func() {
			w.mu.Lock()
			if !w.armed || w.gen != myGen {
				w.mu.Unlock()
				return
			}
			w.armed = false
			w.mu.Unlock()
			w.cancel()
		})
	} else {
		w.timer.Reset(d)
	}
	w.mu.Unlock()
}

func (w *writeWatchdog) disarm() {
	w.mu.Lock()
	w.armed = false
	if w.timer != nil && !w.timer.Stop() {
		// Timer already fired; invalidate its generation so a racing callback cannot cancel a subsequent frame.
		w.gen++
		w.timer = nil
	}
	w.mu.Unlock()
}
