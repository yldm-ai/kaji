//go:build !js

// Package eventhooks delivers the daemon's events to the webhook of its config.
package eventhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v5"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// queueSize bounds the events that wait for a slow or unreachable receiver; further ones are dropped.
	queueSize      = 1024
	attemptTimeout = 10 * time.Second
	// maxTries is for a receiver that answers with an error. One that does not answer is tried until the event is maxAge old.
	maxTries = 5
	maxAge   = 24 * time.Hour
	// maxRetryDelay is also about how long the events wait after an unreachable receiver is back.
	maxRetryDelay = 15 * time.Second
	// backlogSettle is how long a new summary of old events waits for more of them: a host whose link is back sends what it has at once.
	backlogSettle = time.Second
	// backlogJumpDelay is how long routine events must sit waiting before urgent approval or escalation events jump ahead of them; shorter bursts keep causal FIFO order (such as session.state before session.question).
	backlogJumpDelay = 100 * time.Millisecond
	// latencySamples is how many deliveries the latency is taken from.
	latencySamples = 1000
)

// errClosing ends the attempts of an event that the next run of the daemon delivers.
var errClosing = errors.New("the daemon is stopping")

// errOutdated ends the attempts of an event that the summary of old events takes in.
var errOutdated = errors.New("the event is too old")

type cachedUnixSec struct {
	sec int64
	str string
}

// Sender posts events one at a time, in the order they were emitted. An event that fails is retried before the next one is sent. What is not delivered when the daemon stops waits in a file for its next start. What gets older than protocol.StaleEventAge is counted in one summary instead, unless it is a failure.
type Sender struct {
	serverID   string
	config     func() protocol.EventWebhookConfig
	log        *slog.Logger
	client     *http.Client
	retryDelay time.Duration
	size       int
	// file keeps the waiting events; empty keeps them in memory only.
	file string

	mu      sync.Mutex
	numbers numbers
	closed  bool
	// queue holds the waiting events, and first the one being sent when sending is set.
	queue   []protocol.HookEvent
	sending bool
	// onDisk says that file has events, so it has to follow the queue.
	onDisk      bool
	deliveredAt time.Time
	lastError   string
	// routineSince is when the oldest waiting routine event entered s.queue; zero while none wait.
	routineSince time.Time
	// settled is when a summary of old events may go out.
	settled time.Time
	// took has the time from event to receiver of the last deliveries, and tookNext where the next one goes once it is full.
	took     []time.Duration
	tookNext int
	// wake tells run of a new event, and closing that Close was called.
	wake    chan struct{}
	closing chan struct{}

	reqTmpl atomic.Pointer[cachedReqTemplate]
	lastSec atomic.Pointer[cachedUnixSec]

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
}

type cachedReqTemplate struct {
	rawURL string
	req    *http.Request
}

type bytesReadCloser struct {
	bytes.Reader
}

func (*bytesReadCloser) Close() error { return nil }

var (
	hdrContentTypeJSON     = []string{"application/json"}
	hdrUserAgentKaji       = []string{"Kaji"}
	genericTimestampHeader = schedule.WebhookTimestampHeader(protocol.WebhookPresetGenericHMAC)
)

// postRequest is one request with its body and headers. It is made anew for each: the transport may still read an earlier one after Do returned an error.
type postRequest struct {
	req  http.Request
	body bytesReadCloser
	hdr  http.Header
	vals [4]string
}

type delivery struct {
	id, eventType string
	body          []byte
	// at is when the event happened; an unreachable receiver is tried until it is too long ago.
	at time.Time
	// outdated reports whether the event should no longer be sent as it is; nil never does.
	outdated func() bool
}

// New starts a sender, which first sends what file has from the last run. read is called for every event, so a changed config applies at once.
func New(serverID, file string, read func() protocol.EventWebhookConfig, log *slog.Logger) *Sender {
	return newSender(serverID, file, read, log, queueSize, time.Second)
}

func newSender(serverID, file string, read func() protocol.EventWebhookConfig, log *slog.Logger, size int, retryDelay time.Duration) *Sender {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Sender{
		serverID: serverID, file: file, config: read, log: log, size: size, retryDelay: retryDelay,
		// A redirect would turn the POST into a GET without the event, so it counts as a failure.
		client: &http.Client{Timeout: attemptTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		wake:   make(chan struct{}, 1), closing: make(chan struct{}), ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
	s.numbers.load(s.numbersFile(), log)
	s.load()
	go s.run()
	return s
}

// load takes up the events that the last run did not deliver, with their IDs and numbers. Those of a version whose numbers did not last get new ones.
func (s *Sender) load() {
	if s.file == "" {
		return
	}
	b, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil {
		err = json.Unmarshal(b, &s.queue)
	}
	if err != nil {
		s.log.Warn("event webhook: read the waiting events", "error", err)
		s.queue = nil
	}
	for i := range s.queue {
		if s.queue[i].Stream != "" && s.queue[i].Stream != s.numbers.Stream {
			s.queue[i].Stream, s.queue[i].Sequence, s.queue[i].HostSequence = "", 0, 0
		}
	}
	s.onDisk = len(s.queue) > 0
}

func (s *Sender) numbersFile() string {
	if s.file == "" {
		return ""
	}
	return strings.TrimSuffix(s.file, ".json") + "-numbers.json"
}

// saveNumbersLocked keeps the numbers ahead of those in use on disk.
func (s *Sender) saveNumbersLocked() {
	if err := s.numbers.save(s.numbersFile(), false); err != nil {
		s.log.Warn("event webhook: save the numbers of the events", "error", err)
	}
}

// saveLocked writes the waiting events down, or removes the file when there are none.
func (s *Sender) saveLocked() {
	if s.file == "" {
		return
	}
	var err error
	if len(s.queue) == 0 {
		if err = os.Remove(s.file); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	} else {
		var b []byte
		if b, err = json.Marshal(s.queue); err == nil {
			err = config.WriteFileAtomic(s.file, b, 0o600)
		}
	}
	if err != nil {
		s.log.Warn("event webhook: save the waiting events", "error", err)
		return
	}
	s.onDisk = len(s.queue) > 0
}

// Wants reports whether an event of this type would be sent, for callers whose events take work to build.
func (s *Sender) Wants(eventType string) bool { return s.config().Wants(eventType) }

// Sequence is the number of the last event that was queued.
func (s *Sender) Sequence() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.numbers.Sequence
	for i := range s.queue {
		if s.queue[i].Sequence == 0 {
			n++
		}
	}
	return n
}

// Emit queues ev. Urgent approval and escalation events jump ahead of waiting routine events and evict a waiting routine event rather than being dropped when the queue is full. Sequence numbers are assigned in delivery order so the receiver never sees a lower sequence after an urgent jump. It fills in the ID, the time and the server unless ev has them, as an event of another daemon does. It never blocks.
func (s *Sender) Emit(ev protocol.HookEvent) {
	if !s.Wants(ev.Type) {
		return
	}
	if ev.ID == "" {
		ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	}
	if ev.ServerID == "" {
		ev.ServerID = s.serverID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	now := time.Now()
	ev.Summary = ev.Describe()
	first := 0
	if s.sending {
		first = 1
	}
	waiting := len(s.queue) - first
	if waiting >= s.size && s.sweepLocked(now) {
		waiting = len(s.queue) - first
	}
	backedUp := s.lastError != "" || waiting >= s.size || (first < len(s.queue) && s.queue[first].Backlog != nil) || (!s.routineSince.IsZero() && now.Sub(s.routineSince) >= backlogJumpDelay)
	if waiting >= s.size {
		if ev.Urgent() {
			if drop := s.findRoutineLocked(first); drop >= 0 {
				dropped := s.queue[drop]
				s.queue = slices.Delete(s.queue, drop, drop+1)
				s.log.Warn("event webhook: routine event dropped to make room for urgent event", "dropped", dropped.Type, "droppedId", dropped.ID, "event", ev.Type, "id", ev.ID)
			} else {
				s.log.Warn("event webhook: event dropped, too many are waiting", "event", ev.Type, "id", ev.ID)
				return
			}
		} else {
			s.log.Warn("event webhook: event dropped, too many are waiting", "event", ev.Type, "id", ev.ID)
			return
		}
	}
	if ev.Urgent() && backedUp {
		pos := first
		for pos < len(s.queue) && s.queue[pos].Urgent() {
			pos++
		}
		s.queue = slices.Insert(s.queue, pos, ev)
	} else {
		if !ev.Urgent() && s.routineSince.IsZero() {
			s.routineSince = now
		}
		s.queue = append(s.queue, ev)
	}
	if s.findRoutineLocked(first) < 0 {
		s.routineSince = time.Time{}
	}
	if s.onDisk {
		s.saveLocked()
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Sender) findRoutineLocked(first int) int {
	for i := first; i < len(s.queue); i++ {
		if !s.queue[i].Urgent() {
			return i
		}
	}
	return -1
}

// Delivery tells how the deliveries go.
func (s *Sender) Delivery() protocol.WebhookDelivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := protocol.WebhookDelivery{Waiting: len(s.queue), Error: s.lastError, Latency: protocol.NewEventLatency(s.took)}
	if !s.deliveredAt.IsZero() {
		at := s.deliveredAt.UTC()
		out.DeliveredAt = &at
	}
	return out
}

// Test posts ev at once and once, past the waiting events and whether or not its type is one to send. It returns the event as sent and the HTTP status of the answer, 0 without one.
func (s *Sender) Test(ctx context.Context, ev protocol.HookEvent) (protocol.HookEvent, int, error) {
	ev.ID, ev.Time, ev.Test = uuid.NewString(), time.Now().UTC(), true
	if ev.ServerID == "" {
		ev.ServerID = s.serverID
	}
	ev.Summary = ev.Describe()
	body, err := json.Marshal(ev)
	if err != nil {
		return ev, 0, err
	}
	code, err := s.send(ctx, s.config(), delivery{id: ev.ID, eventType: ev.Type, body: body})
	if perm, ok := errors.AsType[*backoff.PermanentError](err); ok {
		err = perm.Err
	}
	return ev, code, err
}

// Close takes no more events and gives the queued ones grace to go out. The rest is kept for the next start.
func (s *Sender) Close(grace time.Duration) {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.closing)
	}
	s.mu.Unlock()
	t := time.AfterFunc(grace, s.cancel)
	<-s.done
	t.Stop()
	s.cancel()
}

// sweepLocked replaces the waiting events that are too old with one summary at the end of the queue, which takes in an earlier one, and reports whether there were any. The event being sent stays.
func (s *Sender) sweepLocked(now time.Time) bool {
	first := 0
	if s.sending {
		first = 1
	}
	if !slices.ContainsFunc(s.queue[first:], func(ev protocol.HookEvent) bool { return ev.Stale(now) }) {
		return false
	}
	backlog, summarized := &protocol.HookBacklog{}, false
	queue := slices.Clone(s.queue[:first])
	for _, ev := range s.queue[first:] {
		if ev.Backlog == nil && !ev.Stale(now) {
			queue = append(queue, ev)
			continue
		}
		summarized = summarized || ev.Backlog != nil
		backlog.Add(&ev)
	}
	// A new ID each time: the receiver may have an earlier summary although its answer got lost.
	sum := protocol.HookEvent{ID: uuid.NewString(), Type: protocol.HookEventsBacklog, Time: now.UTC(), ServerID: s.serverID, Backlog: backlog}
	sum.Summary = sum.Describe()
	s.queue = append(queue, sum)
	if !summarized {
		s.settled = now.Add(backlogSettle)
	}
	if s.onDisk {
		s.saveLocked()
	}
	return true
}

// outdated reports whether ev, which could not be delivered yet, has to go through sweepLocked: it got too old, or is a summary and more events did.
func (s *Sender) outdated(ev protocol.HookEvent) bool {
	now := time.Now()
	if ev.Backlog == nil {
		return ev.Stale(now)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.queue, func(ev protocol.HookEvent) bool { return ev.Stale(now) })
}

// next waits for the first waiting event. It returns false once the sender is closed and nothing is left to try.
func (s *Sender) next() (protocol.HookEvent, bool) {
	for {
		s.mu.Lock()
		closed := s.closed
		if len(s.queue) > 0 {
			s.sweepLocked(time.Now())
			ev := &s.queue[0]
			if wait := time.Until(s.settled); ev.Backlog != nil && wait > 0 && !closed {
				s.mu.Unlock()
				t := time.NewTimer(wait)
				select {
				case <-t.C:
				case <-s.wake:
				case <-s.closing:
				}
				t.Stop()
				continue
			}
			if ev.Sequence == 0 || ev.Stream != s.numbers.Stream {
				s.numbers.next(ev)
				s.saveNumbersLocked()
			}
			s.sending = true
			out := *ev
			s.mu.Unlock()
			return out, s.ctx.Err() == nil
		}
		s.mu.Unlock()
		if closed {
			return protocol.HookEvent{}, false
		}
		select {
		case <-s.wake:
		case <-s.closing:
		}
	}
}

func (s *Sender) run() {
	defer close(s.done)
	defer s.keep()
	for {
		ev, ok := s.next()
		if !ok {
			return
		}
		body, err := json.Marshal(ev)
		if err == nil {
			err = s.deliver(delivery{id: ev.ID, eventType: ev.Type, body: body, at: ev.Time, outdated: func() bool { return s.outdated(ev) }})
		}
		if errors.Is(err, errOutdated) {
			s.mu.Lock()
			s.sending = false
			s.mu.Unlock()
			continue
		}
		if err != nil && (errors.Is(err, errClosing) || s.ctx.Err() != nil) {
			return
		}
		if err != nil {
			s.log.Warn("event webhook: event not delivered", "event", ev.Type, "id", ev.ID, "error", err)
		}
		s.mu.Lock()
		s.queue[0] = protocol.HookEvent{}
		s.queue, s.sending = s.queue[1:], false
		if s.findRoutineLocked(0) < 0 {
			s.routineSince = time.Time{}
		}
		if s.onDisk {
			s.saveLocked()
		}
		s.mu.Unlock()
	}
}

// measure remembers how long an event took. The clock of the host it is from can be ahead.
func (s *Sender) measure(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d = max(d, 0)
	if len(s.took) < latencySamples {
		s.took = append(s.took, d)
		return
	}
	s.took[s.tookNext] = d
	s.tookNext = (s.tookNext + 1) % latencySamples
}

// keep saves what is left when the sender ends.
func (s *Sender) keep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.numbers.save(s.numbersFile(), true); err != nil {
		s.log.Warn("event webhook: save the numbers of the events", "error", err)
	}
	if len(s.queue) == 0 {
		return
	}
	s.saveLocked()
	if !s.onDisk {
		s.log.Warn("event webhook: events not delivered", "events", len(s.queue), "error", s.lastError)
	}
}

// deliver sends d until the receiver takes it, refuses it, answered maxTries times with an error or was out of reach for maxAge.
func (s *Sender) deliver(d delivery) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	var wait *backoff.ExponentialBackOff
	for answers := 0; ; {
		code, err := s.post(d)
		s.note(code, err)
		if err == nil && code != 0 && !d.at.IsZero() && d.eventType != protocol.HookEventsBacklog {
			s.measure(time.Since(d.at))
		}
		if err == nil {
			return nil
		}
		if perm, ok := errors.AsType[*backoff.PermanentError](err); ok {
			return perm.Err
		}
		if code != 0 {
			answers++
		}
		if answers >= maxTries || code == 0 && time.Since(d.at) > maxAge {
			return err
		}
		if wait == nil {
			// Most deliveries succeed at the first attempt and need none of this.
			wait = backoff.NewExponentialBackOff()
			wait.InitialInterval, wait.MaxInterval = s.retryDelay, maxRetryDelay
			s.mu.Lock()
			s.saveLocked()
			s.mu.Unlock()
			s.log.Info("event webhook: a delivery failed and is tried again", "event", d.eventType, "id", d.id, "error", err)
		}
		// A stopping daemon has no time for a receiver that is away. The next start tries again.
		closing := s.closing
		if code != 0 {
			closing = nil
		}
		t := time.NewTimer(wait.NextBackOff())
		select {
		case <-s.ctx.Done():
			t.Stop()
			return s.ctx.Err()
		case <-closing:
			t.Stop()
			return errClosing
		case <-t.C:
		}
		if d.outdated != nil && d.outdated() {
			return errOutdated
		}
	}
}

// note remembers how the last attempt went.
func (s *Sender) note(code int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil && s.ctx.Err() == nil:
		s.lastError = err.Error()
	case err == nil && code != 0:
		s.deliveredAt, s.lastError = time.Now(), ""
	}
}

func (s *Sender) requestTemplate(rawURL string) (*http.Request, error) {
	if tmpl := s.reqTmpl.Load(); tmpl != nil && tmpl.rawURL == rawURL {
		return tmpl.req, nil
	}
	req, err := http.NewRequest(http.MethodPost, rawURL, nil)
	if err != nil {
		return nil, err
	}
	s.reqTmpl.Store(&cachedReqTemplate{rawURL: rawURL, req: req})
	return req, nil
}

// post makes one attempt, unless the event was switched off while it waited.
func (s *Sender) post(d delivery) (int, error) {
	cfg := s.config()
	if !cfg.Wants(d.eventType) && (cfg.URL == "" || d.eventType != protocol.HookEventsBacklog) {
		return 0, nil
	}
	return s.send(s.ctx, cfg, d)
}

// send makes one request and returns the status of the answer, 0 without one. Its errors leave the URL out, which may hold a credential.
func (s *Sender) send(ctx context.Context, cfg protocol.EventWebhookConfig, d delivery) (int, error) {
	tmpl, err := s.requestTemplate(cfg.URL)
	if err != nil {
		return 0, backoff.Permanent(errors.New("invalid URL"))
	}
	sc := &postRequest{hdr: make(http.Header, 6)}
	sc.req = *tmpl.WithContext(ctx)
	sc.body.Reset(d.body)
	sc.req.Body = &sc.body
	sc.req.ContentLength = int64(len(d.body))

	hdr := sc.hdr
	hdr["Content-Type"] = hdrContentTypeJSON
	hdr["User-Agent"] = hdrUserAgentKaji
	// The names are those that the generic HMAC preset of Kaji's own webhooks reads.
	sc.vals[2], sc.vals[3] = d.id, d.eventType
	hdr["X-Webhook-Id"], hdr["X-Webhook-Event"] = sc.vals[2:3:3], sc.vals[3:4:4]
	if cfg.Secret != "" {
		const preset = protocol.WebhookPresetGenericHMAC
		ts := time.Now().Unix()
		name, sig := schedule.SignWebhook(preset, cfg.Secret, d.body, ts)
		sc.vals[0] = sig
		if c := s.lastSec.Load(); c != nil && c.sec == ts {
			sc.vals[1] = c.str
		} else {
			str := strconv.FormatInt(ts, 10)
			s.lastSec.Store(&cachedUnixSec{sec: ts, str: str})
			sc.vals[1] = str
		}
		hdr[name] = sc.vals[0:1:1]
		hdr[genericTimestampHeader] = sc.vals[1:2:2]
	}
	sc.req.Header = hdr
	resp, err := s.client.Do(&sc.req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return 0, err
	}
	defer resp.Body.Close()
	// Read a short answer to its end, so the connection is used again.
	if resp.Body != http.NoBody && resp.ContentLength != 0 {
		_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)
	}
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		return code, nil
	case code >= 500, code == http.StatusTooManyRequests, code == http.StatusRequestTimeout:
		return code, fmt.Errorf("the receiver answered %d", code)
	default:
		return code, backoff.Permanent(fmt.Errorf("the receiver answered %d", code))
	}
}
