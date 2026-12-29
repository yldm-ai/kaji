package client

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

const (
	// pingInterval is how often the daemon is asked for an answer.
	pingInterval = 10 * time.Second
	// silenceLimit is how long a connection may bring nothing at all while a ping is unanswered.
	silenceLimit = 30 * time.Second
	// slowestUplink is the rate, in bytes per second, that what was written ahead of a ping is given to drain at.
	slowestUplink = 8 * 1024
)

// ErrSilent is why a connection ended on which the daemon owed an answer and nothing came for too long.
var ErrSilent = errors.New("the computer stopped answering")

// liveness knows how long a connection has brought nothing while the daemon owes an answer. A write to a computer that went to sleep or off the network still succeeds, and a read only fails minutes later.
type liveness struct {
	// sent counts the bytes written; atomic so every write stays lock-free.
	sent atomic.Int64
	// reading reports whether the read loop is waiting on the socket.
	reading atomic.Bool
	// watching is true while an unanswered ping or an active probe needs l.since kept fresh.
	watching atomic.Bool

	mu sync.Mutex
	// lastTS is the last ping/probe timestamp issued on this connection, kept strictly increasing across clock steps.
	lastTS int64
	// acked counts the bytes that an answered ping proves received.
	acked int64
	// ping is the timestamp of the oldest unanswered ping, 0 when there is none, and pingEnd what was sent ahead of it.
	ping, pingEnd int64
	// since is when the wait for something to arrive began.
	since time.Time
	// probe is the timestamp of the ping of a check that Probe runs, 0 when none does, probeSince when the check was last asked for, and probeEnd what was sent ahead of its ping, -1 while that waits for the writes before it.
	probe      int64
	probeSince time.Time
	probeEnd   int64
	// probeDone is closed by the answer to the check.
	probeDone chan struct{}
	// drop ends the connection. It is nil while nothing watches the connection.
	drop context.CancelCauseFunc
}

func (l *liveness) wrote(n int) {
	l.sent.Add(int64(n))
}

// nextTimestamp returns a strictly increasing non-zero ping timestamp, immune to backward wall-clock jumps or same-millisecond collisions between pingLoop and Probe.
func (l *liveness) nextTimestamp() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	ts := time.Now().UnixMilli()
	if ts <= l.lastTS {
		ts = l.lastTS + 1
	}
	if ts < 1 {
		ts = 1
	}
	l.lastTS = ts
	return ts
}

// pinged records a ping about to be written. A later one does not restart the wait for the first.
func (l *liveness) pinged(timestamp int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ping == 0 {
		l.ping, l.pingEnd, l.since = timestamp, l.sent.Load(), time.Now()
		l.watching.Store(true)
	}
}

// pingSent refreshes the silence timer once the ping frame has been written, so local write queuing does not consume the daemon's silenceLimit.
func (l *liveness) pingSent(timestamp int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ping == timestamp {
		l.since = time.Now()
	}
}

func (l *liveness) answered(timestamp int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ping != 0 && (timestamp == 0 || timestamp >= l.ping) {
		l.ping, l.acked = 0, l.pingEnd
	}
	if l.probe != 0 && timestamp >= l.probe {
		l.probe = 0
		close(l.probeDone)
	}
	l.since = time.Now()
	l.watching.Store(l.ping != 0 || l.probe != 0)
}

// answeredBy records the answer to a ping when envelope data is one.
func (l *liveness) answeredBy(data []byte) {
	var env struct {
		Type      protocol.EnvelopeType `json:"type"`
		Timestamp int64                 `json:"timestamp"`
	}
	if jsonUnmarshal(data, &env) == nil && env.Type == protocol.EnvelopePong {
		l.answered(env.Timestamp)
	}
}

// heard starts the wait over, because something arrived or because the time that passed says nothing about the other side.
func (l *liveness) heard() {
	if !l.watching.Load() {
		return
	}
	l.mu.Lock()
	l.since = time.Now()
	l.mu.Unlock()
}

// setReading says whether the read loop waits for the socket. What arrives while it is busy with a frame stays unread there, so that time does not count.
func (l *liveness) setReading(on bool) {
	l.reading.Store(on)
	if !l.watching.Load() {
		return
	}
	l.mu.Lock()
	l.since = time.Now()
	l.mu.Unlock()
}

// silent reports whether the daemon had limit to answer, and the time that what was written ahead of the ping needs on a slow link.
func (l *liveness) silent(limit time.Duration) bool {
	if !l.watching.Load() || !l.reading.Load() {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ping == 0 || !l.reading.Load() {
		return false
	}
	ahead := time.Duration(l.pingEnd-l.acked) * time.Second / slowestUplink
	return time.Since(l.since) > limit+ahead
}

// startProbe begins a check with a ping of timestamp and returns what the answer closes, or nil when that ping is not to be sent. A check that runs already starts its wait over.
func (l *liveness) startProbe(timestamp int64) <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.drop == nil {
		return nil
	}
	l.probeSince = time.Now()
	if l.probe != 0 {
		return nil
	}
	l.probe, l.probeEnd, l.probeDone = timestamp, -1, make(chan struct{})
	l.watching.Store(true)
	return l.probeDone
}

// end drops a connection that is watched.
func (l *liveness) end() {
	l.mu.Lock()
	drop := l.drop
	l.mu.Unlock()
	if drop != nil {
		drop(ErrSilent)
	}
}

// probeSent records that the ping of the check with timestamp is about to be written.
func (l *liveness) probeSent(timestamp int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.probe == timestamp {
		l.probeEnd = l.sent.Load()
	}
}

// probed reports whether the check with timestamp is over, and whether it failed: nothing arrived for limit, or for as long as what was sent ahead of its ping needs on a slow link.
func (l *liveness) probed(timestamp int64, limit time.Duration) (over, failed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.probe != timestamp {
		return true, false
	}
	since := l.probeSince
	if l.since.After(since) {
		since = l.since
	}
	end := l.probeEnd
	if end < 0 {
		end = l.sent.Load()
	}
	ahead := time.Duration(end-l.acked) * time.Second / slowestUplink
	failed = l.reading.Load() && time.Since(since) > limit+ahead
	return failed, failed
}

// Probe finds out whether the daemon still answers, and drops the connection when nothing arrives for limit. It is for a moment at which the connection may have died without a sign, as when this computer slept, and finds that out sooner than watchSilence, which it leaves alone. It does not wait: the channel is closed by the answer, for which nothing counts that was sent before the question. It is nil when a check runs already and for a connection that is not watched.
func (c *Client) Probe(limit time.Duration) (answered <-chan struct{}) {
	h := c.activeTransport.Load()
	if h == nil {
		return nil
	}
	timestamp := h.live.nextTimestamp()
	if answered = h.live.startProbe(timestamp); answered == nil {
		return nil
	}
	// The write waits for those before it, which on a dead connection may never end.
	go func() {
		ping, _ := jsonMarshal(&protocol.Envelope{Type: protocol.EnvelopePing, Timestamp: timestamp})
		c.writeMu.Lock()
		defer c.writeMu.Unlock()
		h.live.probeSent(timestamp)
		ctx, cancel := context.WithTimeout(context.Background(), minWriteTime)
		defer cancel()
		_ = c.writeLocked(ctx, websocket.MessageText, ping)
	}()
	go func() {
		for {
			time.Sleep(limit / 20)
			if c.activeTransport.Load() != h {
				return
			}
			over, failed := h.live.probed(timestamp, limit)
			if failed {
				h.live.drop(ErrSilent)
			}
			if over {
				return
			}
		}
	}()
	return answered
}

// Drop ends the connection as if it was lost.
func (c *Client) Drop() {
	if h := c.activeTransport.Load(); h != nil {
		h.live.end()
	}
}

// watchSilence drops a connection whose other side is gone, which ends the read loop as any lost connection does.
func (c *Client) watchSilence(ctx context.Context, transport relay.Transport, live *liveness, drop context.CancelCauseFunc) {
	// A route travels over a connection that is watched itself, and neither a route nor a browser shows a large frame arriving, which would look like silence here.
	if _, routed := transport.(*RouteTransport); routed || runtime.GOOS == "js" {
		return
	}
	live.mu.Lock()
	live.since, live.drop = time.Now(), drop
	live.mu.Unlock()
	every := c.silenceLimit / 6
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		wait := time.Now()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if h := c.activeTransport.Load(); h == nil || h.live != live || c.lostAtomic.Load() {
			return
		}
		// The process or machine was suspended (monotonic pauses on macOS sleep while wall clock jumps), and answers may be waiting in the socket.
		now := time.Now()
		wall := now.Round(0).Sub(wait.Round(0))
		if now.Sub(wait) > 2*every || wall > 2*every || wall < -every {
			live.heard()
			continue
		}
		if live.silent(c.silenceLimit) {
			drop(ErrSilent)
			return
		}
	}
}
