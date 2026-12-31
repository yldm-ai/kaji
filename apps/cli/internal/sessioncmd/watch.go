//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionWatch collects pushed session updates and stream events without ever blocking the client's read loop, so RPC replies keep flowing while a command is busy printing.
type sessionWatch struct {
	mu      sync.Mutex
	queue   []watchEvent
	notify  chan struct{}
	discErr error
}

type watchEvent struct {
	update *protocol.SessionSnapshot
	stream *protocol.SessionStreamEvent
}

func newSessionWatch() *sessionWatch {
	return &sessionWatch{notify: make(chan struct{}, 1)}
}

func (w *sessionWatch) push(ev watchEvent) {
	w.mu.Lock()
	w.queue = append(w.queue, ev)
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *sessionWatch) handlers() client.EventHandlers {
	return client.EventHandlers{
		OnSessionUpdate: func(s protocol.SessionSnapshot) {
			snap := s
			w.push(watchEvent{update: &snap})
		},
		OnStreamEvent: func(e protocol.SessionStreamEvent) {
			ev := e
			w.push(watchEvent{stream: &ev})
		},
		OnDisconnect: func(err error) {
			w.mu.Lock()
			if err == nil {
				err = errors.New("connection to daemon closed")
			}
			w.discErr = err
			w.mu.Unlock()
			select {
			case w.notify <- struct{}{}:
			default:
			}
		},
	}
}

// watchEach passes the events of one connection on to each of watches, for sessions that are waited for at the same time.
func watchEach(watches []*sessionWatch) client.EventHandlers {
	each := make([]client.EventHandlers, len(watches))
	for i, w := range watches {
		each[i] = w.handlers()
	}
	return client.EventHandlers{
		OnSessionUpdate: func(s protocol.SessionSnapshot) {
			for _, h := range each {
				h.OnSessionUpdate(s)
			}
		},
		OnDisconnect: func(err error) {
			for _, h := range each {
				h.OnDisconnect(err)
			}
		},
	}
}

// drain returns queued events and the disconnect error, if any.
func (w *sessionWatch) drain() ([]watchEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	q := w.queue
	w.queue = nil
	return q, w.discErr
}

// waitOutcome is the result of waiting for a session, using Paseo's run/wait status vocabulary.
type waitOutcome struct {
	Status      string // completed | timeout | permission | question | error | canceled | queued | withdrawn
	Session     protocol.SessionSnapshot
	LastMessage string
	QueuedID    string // the message that still waits in the session's queue, with the status queued
}

// waitChunk is the per-RPC wait window; long or unlimited waits are split into chunks so no single request outlives the client's RPC deadline.
const waitChunk = 10 * time.Minute

// waitingPoll is how often a session that ended its turn to wait for others is looked at again.
const waitingPoll = 500 * time.Millisecond

// waitForSession blocks until the session's work ends (a turn that ends to wait for other sessions, background subagents or a lock is not the end), it asks for permission or an answer, or the timeout expires (0 means no limit). With queuedID, the ID a sent message has in the session's queue, it also ends once that message is withdrawn. onEvent, when set, receives every stream event for the session while waiting.
func waitForSession(ctx context.Context, cl *client.Client, w *sessionWatch, sessionID, queuedID string, timeout time.Duration, onEvent func(protocol.SessionStreamEvent)) (waitOutcome, error) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	type rpcResult struct {
		res protocol.WaitForFinishResponse
		err error
	}
	resCh := make(chan rpcResult, 1)
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for {
			chunk := waitChunk
			if !deadline.IsZero() {
				remaining := time.Until(deadline)
				if remaining <= 0 {
					snap, err := cl.GetSession(wctx, sessionID)
					resCh <- rpcResult{res: protocol.WaitForFinishResponse{Session: snap, TimedOut: true}, err: err}
					return
				}
				if remaining < chunk {
					chunk = remaining
				}
			}
			cctx, ccancel := context.WithTimeout(wctx, chunk+30*time.Second)
			// Rounded up, because the daemon reads 0 as its own default of a minute.
			res, err := cl.WaitForQueuedMessage(cctx, sessionID, queuedID, int((chunk+time.Millisecond-1)/time.Millisecond))
			ccancel()
			if err == nil && !res.TimedOut && !res.Withdrawn && res.Session.WaitingOn != nil && blockedOn(res.Session) == "" {
				select {
				case <-wctx.Done():
					return
				case <-time.After(waitingPoll):
				}
				continue
			}
			if err != nil || !res.TimedOut {
				resCh <- rpcResult{res: res, err: err}
				return
			}
			if !deadline.IsZero() && !time.Now().Before(deadline) {
				resCh <- rpcResult{res: res}
				return
			}
		}
	}()

	for {
		select {
		case r := <-resCh:
			if r.err != nil {
				return waitOutcome{}, r.err
			}
			flushWatch(w, sessionID, onEvent)
			return classifyWait(r.res), nil
		case <-w.notify:
			evs, discErr := w.drain()
			for _, ev := range evs {
				if ev.stream != nil && ev.stream.SessionID == sessionID && onEvent != nil {
					onEvent(*ev.stream)
				}
				if ev.update != nil && ev.update.ID == sessionID {
					if status := blockedOn(*ev.update); status != "" {
						return waitOutcome{Status: status, Session: *ev.update}, nil
					}
				}
			}
			if discErr != nil {
				return waitOutcome{}, discErr
			}
		case <-ctx.Done():
			return waitOutcome{}, ctx.Err()
		}
	}
}

// waitForMessage is waitForSentMessage over a connection that comes back when the daemon does. print, when set, writes what the session says meanwhile, also what it said while the connection was gone.
func (c *runConn) waitForMessage(ctx context.Context, sessionID, queuedID string, timeout time.Duration, print *timelineWriter) (out waitOutcome, err error) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	var onEvent func(protocol.SessionStreamEvent)
	if print != nil {
		onEvent = print.handle
	}
	err = c.goOn(ctx, deadline, func(again bool) error {
		left := timeout
		if again {
			if !deadline.IsZero() {
				left = max(time.Until(deadline), time.Millisecond)
			}
			snap, err := c.sinceGap(ctx, sessionID, print)
			if err != nil {
				return err
			}
			if status := blockedOn(snap); status != "" {
				out = waitOutcome{Status: status, Session: snap}
				return nil
			}
		}
		out, err = waitForSentMessage(ctx, c.Client, c.watch, sessionID, queuedID, left, onEvent)
		return err
	})
	return out, err
}

// sinceGap returns the session as it is after a time without a connection and has print write the rows of that time.
func (c *runConn) sinceGap(ctx context.Context, sessionID string, print *timelineWriter) (protocol.SessionSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
	defer cancel()
	snap, err := c.GetSession(ctx, sessionID)
	if err != nil || print == nil {
		return snap, err
	}
	rows, err := fetchAllTimeline(ctx, c.Client, sessionID)
	if err != nil {
		return snap, err
	}
	print.catchUp(rows)
	return snap, nil
}

func flushWatch(w *sessionWatch, sessionID string, onEvent func(protocol.SessionStreamEvent)) {
	evs, _ := w.drain()
	if onEvent == nil {
		return
	}
	for _, ev := range evs {
		if ev.stream != nil && ev.stream.SessionID == sessionID {
			onEvent(*ev.stream)
		}
	}
}

func classifyWait(res protocol.WaitForFinishResponse) waitOutcome {
	out := waitOutcome{Session: res.Session, LastMessage: res.LastMessage}
	switch blocked := blockedOn(res.Session); {
	case res.Withdrawn:
		out.Status = "withdrawn"
	case blocked != "":
		out.Status = blocked
	case res.TimedOut:
		out.Status = "timeout"
	case res.Session.Status == protocol.SessionStatusError:
		out.Status = "error"
	case res.Canceled:
		out.Status = "canceled"
	default:
		out.Status = "completed"
	}
	return out
}

// parseKeyValues parses repeated key=value flags; comma-separated pairs are accepted too.
func parseKeyValues(flagName string, values []string) (map[string]string, error) {
	out := map[string]string{}
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			eq := strings.IndexByte(part, '=')
			if eq <= 0 {
				return nil, fmt.Errorf("invalid %s %q: expected key=value", flagName, part)
			}
			out[part[:eq]] = part[eq+1:]
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// parseEnvFlags parses repeated --env key=value flags. Values may contain commas, so pairs are never split.
func parseEnvFlags(values []string) (map[string]string, error) {
	out := map[string]string{}
	for _, raw := range values {
		eq := strings.IndexByte(raw, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("invalid --env %q: expected key=value", raw)
		}
		out[raw[:eq]] = raw[eq+1:]
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// fetchAllTimeline pages through a session's active timeline (the daemon caps pages at 1000 rows).
func fetchAllTimeline(ctx context.Context, cl *client.Client, sessionID string) ([]protocol.TimelineRow, error) {
	var rows []protocol.TimelineRow
	var after int64
	for {
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, AfterSequence: after, Limit: 1000})
		if err != nil {
			return nil, err
		}
		rows = append(rows, page.Rows...)
		if !page.HasMore || len(page.Rows) == 0 {
			return rows, nil
		}
		after = page.Rows[len(page.Rows)-1].Sequence
	}
}

func normalizeTimelineFilter(filter string) string {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return ""
	}
	for i := 0; i < len(filter); i++ {
		c := filter[i]
		if (c >= 'A' && c <= 'Z') || c >= 0x80 {
			return strings.ToLower(filter)
		}
	}
	return filter
}

// selectRows applies --since, --filter and --tail to persisted rows.
func selectRows(rows []protocol.TimelineRow, since time.Time, filter string, tail int) []protocol.TimelineRow {
	normFilter := normalizeTimelineFilter(filter)
	hasSince := !since.IsZero()
	if !hasSince && normFilter == "" {
		if tail >= 0 && len(rows) > tail {
			return rows[len(rows)-tail:]
		}
		return rows
	}
	if tail == 0 || len(rows) == 0 {
		return nil
	}
	var stackIdx [256]int
	if tail > 0 {
		// Scan backward and stop as soon as we have tail matches, avoiding repeated TimelineRow slice-growth copies.
		var revIdx []int
		if tail <= len(stackIdx) {
			revIdx = stackIdx[:0]
		} else {
			revIdx = make([]int, 0, min(tail, len(rows)))
		}
		for i := len(rows) - 1; i >= 0; i-- {
			r := &rows[i]
			if hasSince && r.Timestamp.Before(since) {
				continue
			}
			if normFilter != "" && !matchesNormalizedTimelineFilter(&r.Item, normFilter) {
				continue
			}
			revIdx = append(revIdx, i)
			if len(revIdx) == tail {
				break
			}
		}
		if len(revIdx) == 0 {
			return nil
		}
		out := make([]protocol.TimelineRow, len(revIdx))
		for i := range revIdx {
			out[i] = rows[revIdx[len(revIdx)-1-i]]
		}
		return out
	}
	// No tail limit: collect matching indices first so out is allocated once at exact capacity.
	idx := stackIdx[:0]
	for i := range rows {
		r := &rows[i]
		if hasSince && r.Timestamp.Before(since) {
			continue
		}
		if normFilter != "" && !matchesNormalizedTimelineFilter(&r.Item, normFilter) {
			continue
		}
		idx = append(idx, i)
	}
	if len(idx) == 0 {
		return nil
	}
	out := make([]protocol.TimelineRow, len(idx))
	for i, rowIdx := range idx {
		out[i] = rows[rowIdx]
	}
	return out
}
