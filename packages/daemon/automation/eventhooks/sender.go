//go:build !js

// Package eventhooks delivers the daemon's events to the webhook of its config.
package eventhooks

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v5"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// queueSize bounds the events that wait for a slow or unreachable receiver; what is not important goes into one summary when there are more.
	queueSize      = 1024
	attemptTimeout = 10 * time.Second
	// maxTries is for a receiver that answers with an error. One that does not answer is tried until the event is maxAge old.
	maxTries = 5
	maxAge   = 24 * time.Hour
	// maxRetryDelay is also about how long the events wait after an unreachable receiver is back.
	maxRetryDelay = 15 * time.Second
	// maxUrgentDelay is maxRetryDelay for important events and those that ask for somebody.
	maxUrgentDelay = 2 * time.Second
	// maxRefusedDelay is the longest wait before an important event is tried again that the receiver refused. For a new question it is maxRetryDelay.
	maxRefusedDelay = 5 * time.Minute
	// backlogSettle is how long a new summary of old events waits for more of them: a host whose link is back sends what it has at once.
	backlogSettle = time.Second
	// standingRetry is how long an old question is kept back before the sender asks again whether it is still open.
	standingRetry = time.Second
	// latencySamples is how many deliveries the latency is taken from.
	latencySamples = 1000
)

// errClosing ends the attempts of an event that the next run of the daemon delivers.
var errClosing = errors.New("the daemon is stopping")

// errOutdated ends the attempts of an event that the summary of old events takes in.
var errOutdated = errors.New("the event is too old")

// unansweredError is that of an attempt that reached the receiver and got no answer. It may have the event all the same.
type unansweredError struct{ error }

func (e unansweredError) Unwrap() error { return e.error }

// Standing is what a Sender hears about a question that waited for longer than protocol.StaleEventAge.
type Standing int

const (
	// StandingUnknown keeps the question back, as while its host is away.
	StandingUnknown Standing = iota
	// StandingOver says that nobody waits for an answer any more, so the question is only counted.
	StandingOver
	// StandingOpen says that the session still waits. The event that comes with it tells so as news, and the old one is counted.
	StandingOpen
)

// passedBy is an event without an answer, which lets the others by until it is tried again.
type passedBy struct {
	due time.Time
	// tries counts the attempts, and refused those after which the receiver took another event, so that it is this one it cannot take. accepted is Sender.accepted at the last attempt.
	tries, refused, accepted int
	// unanswered says that the receiver had it at the last attempt and gave no answer.
	unanswered bool
	// held says that it is an old question of which is not known whether it is still open.
	held bool
}

type cachedUnixSec struct {
	sec int64
	str string
}

// Sender posts events in three lanes that do not wait for each other: what asks for somebody (protocol.HookEvent.Asks), what else is important (protocol.HookEvent.Important), and the rest. Each lane has numbers of its own and sends one event at a time, the most severe of those that wait first (mostUrgent). An event that fails is retried before the next one of its lane is sent, but one that is important, or that the receiver took without an answer, lets the others by. What is not delivered when the daemon stops waits in a file for its next start. What gets older than protocol.StaleEventAge is counted in one summary, a question only once standing said whether it is still open, and so is what is not important when too much waits.
type Sender struct {
	serverID string
	config   func() protocol.EventWebhookConfig
	log      *slog.Logger
	client   *http.Client
	// retryDelay is the first wait after a failed attempt, and maxDelay the longest while the receiver cannot be reached.
	retryDelay, maxDelay time.Duration
	size                 int
	// asking and urgent are the lanes of the events that ask for somebody and of the other important ones; nil in those lanes themselves.
	asking, urgent *Sender
	// parent wakes the normal lane when an asking or urgent lane has drained an event.
	parent *Sender
	// standing tells whether the session of an old question still waits. Without it, the summary names those that nothing in the queue ends.
	standing func(protocol.HookEvent) (protocol.HookEvent, Standing)
	// file keeps the waiting events; empty keeps them in memory only.
	file string

	mu      sync.Mutex
	numbers numbers
	closed  bool
	// queue holds the waiting events, and first the one being sent when sending is set.
	queue   []protocol.HookEvent
	sending bool
	// passed has the events of queue that let the others by, by ID, and accepted counts the events that the receiver took.
	passed   map[string]*passedBy
	accepted int
	// checked has the IDs of the old questions that standing answered for.
	checked map[string]bool
	// delivered and lost count the events the receiver took and those given up, for Totals.
	delivered, lost int
	// folded counts the old events of an asking or urgent lane until the summary of the parent takes them in.
	folded *protocol.HookBacklog
	// onDisk says that file has events, so it has to follow the queue.
	onDisk      bool
	deliveredAt time.Time
	lastError   string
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
	eventEncPool           = sync.Pool{
		New: func() any {
			pe := &pooledEventEncoder{}
			pe.buf.Grow(1024)
			return pe
		},
	}
)

type pooledEventEncoder struct {
	buf bytes.Buffer
	enc jsontext.Encoder
}

func marshalEventJSON(ev *protocol.HookEvent) ([]byte, error) {
	pe := eventEncPool.Get().(*pooledEventEncoder)
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, eventJSONMarshalOpts)
	err := jsonv2.MarshalEncode(&pe.enc, ev)
	var out []byte
	if err == nil {
		raw := pe.buf.Bytes()
		if len(raw) > 0 && raw[len(raw)-1] == '\n' {
			raw = raw[:len(raw)-1]
		}
		out = bytes.Clone(raw)
	}
	if pe.buf.Cap() <= 128<<10 {
		eventEncPool.Put(pe)
	}
	return out, err
}

// postRequest is one request with its body and headers. It is made anew for each: the transport may still read an earlier one after Do returned an error.
type postRequest struct {
	req  http.Request
	body bytesReadCloser
	hdr  http.Header
	vals [5]string
}

type delivery struct {
	id, eventType, severity string
	body                    []byte
	// important says to return after the first refusal, since others go first then.
	important bool
	// at is when the event happened; an unreachable receiver is tried until it is too long ago.
	at time.Time
	// renew returns the body as it is to be sent now; nil when it does not change.
	renew func() []byte
	// outdated reports whether the event should no longer be sent as it is; nil never does.
	outdated func() bool
}

// New starts a sender, which first sends what file has from the last run. read is called for every event, so a changed config applies at once. standing, if set, says whether the session of a question that got too old in the queue still waits, and returns the event that tells so now; it is called without a lock, at once.
func New(serverID, file string, read func() protocol.EventWebhookConfig, standing func(protocol.HookEvent) (protocol.HookEvent, Standing), log *slog.Logger) *Sender {
	return startSender(serverID, file, read, standing, log, queueSize, time.Second)
}

func newSender(serverID, file string, read func() protocol.EventWebhookConfig, log *slog.Logger, size int, retryDelay time.Duration) *Sender {
	return startSender(serverID, file, read, nil, log, size, retryDelay)
}

func startSender(serverID, file string, read func() protocol.EventWebhookConfig, standing func(protocol.HookEvent) (protocol.HookEvent, Standing), log *slog.Logger, size int, retryDelay time.Duration) *Sender {
	s := newLane(nil, serverID, file, read, log, size, retryDelay, maxRetryDelay)
	s.asking = newLane(s, serverID, besideFile(file, "-asking"), read, log, size, retryDelay, maxUrgentDelay)
	s.urgent = newLane(s, serverID, besideFile(file, "-urgent"), read, log, size, retryDelay, maxUrgentDelay)
	// Only now, since they look at each other.
	for _, l := range s.lanes() {
		l.standing = standing
		go l.run()
	}
	return s
}

// newLane returns a lane that does not run yet, beside parent unless it is the parent itself.
func newLane(parent *Sender, serverID, file string, read func() protocol.EventWebhookConfig, log *slog.Logger, size int, retryDelay, maxDelay time.Duration) *Sender {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Sender{
		parent: parent, serverID: serverID, file: file, config: read, log: log, size: size, retryDelay: retryDelay, maxDelay: maxDelay, passed: map[string]*passedBy{}, checked: map[string]bool{},
		// A redirect would turn the POST into a GET without the event, so it counts as a failure.
		client: &http.Client{Timeout: attemptTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		wake:   make(chan struct{}, 1), closing: make(chan struct{}), ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
	s.numbers.load(s.numbersFile(), log)
	s.load()
	return s
}

// load takes up the events that the last run did not deliver, with their IDs.
func (s *Sender) load() {
	if s.file == "" {
		return
	}
	b, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil {
		err = jsonv2.Unmarshal(b, &s.queue, eventJSONUnmarshalOpts)
	}
	if err != nil {
		s.log.Warn("event webhook: read the waiting events", "error", err)
		s.queue = nil
	}
	duplicates, hasBacklog := false, false
	seenBacklogs := map[string]struct{}{}
	queue := s.queue[:0]
	for _, ev := range s.queue {
		if ev.Backlog != nil && s.parent != nil {
			// It was folded when the parent had closed already.
			if s.folded == nil {
				s.folded = &protocol.HookBacklog{}
			}
			s.folded.Add(&ev)
			continue
		}
		if ev.Backlog != nil {
			hasBacklog = true
			key := backlogKey(ev)
			if _, ok := seenBacklogs[key]; ok {
				duplicates = true
				continue
			}
			seenBacklogs[key] = struct{}{}
		}
		ev.Severity = ev.Level()
		queue = append(queue, ev)
	}
	s.queue = queue
	s.onDisk = true
	if hasBacklog {
		s.settled = time.Now().Add(backlogSettle)
	}
	if duplicates {
		s.saveLocked()
	}
}

// backlogKey identifies the old events represented by a summary. Retries keep
// an event ID, but a crash while replacing a queue can leave the same summary
// under more than one ID. Keeping one copy prevents replayed backlog from
// occupying the normal lane when a fresh asking event arrives.
func backlogKey(ev protocol.HookEvent) string {
	return backlogKeyParts(ev.ServerID, ev.Backlog)
}

func backlogKeyParts(serverID string, b *protocol.HookBacklog) string {
	if b == nil {
		return ""
	}
	var key strings.Builder
	key.WriteString(serverID)
	key.WriteByte('|')
	key.WriteString(strconv.Itoa(b.Count))
	key.WriteByte('|')
	key.WriteString(b.From.UTC().Format(time.RFC3339Nano))
	key.WriteByte('|')
	key.WriteString(b.To.UTC().Format(time.RFC3339Nano))
	for _, typ := range slices.Sorted(maps.Keys(b.Types)) {
		key.WriteByte('|')
		key.WriteString(typ)
		key.WriteByte('=')
		key.WriteString(strconv.Itoa(b.Types[typ]))
	}
	return key.String()
}

func (s *Sender) numbersFile() string { return besideFile(s.file, "-numbers") }

// besideFile is the name of a file beside file, empty if that is.
func besideFile(file, suffix string) string {
	if file == "" {
		return ""
	}
	return strings.TrimSuffix(file, ".json") + suffix + ".json"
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
		if b, err = jsonv2.Marshal(s.queue, eventJSONMarshalOpts); err == nil {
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

// lanes lists s and the lanes beside it.
func (s *Sender) lanes() []*Sender {
	if s.asking == nil {
		return []*Sender{s}
	}
	return []*Sender{s, s.asking, s.urgent}
}

// Sequence is how many events were queued so far, over the restarts, without those that a summary took in.
func (s *Sender) Sequence() (n int64) {
	for _, l := range s.lanes() {
		l.mu.Lock()
		n += l.numbers.Sequence
		for i := range l.queue {
			if l.queue[i].Sequence == 0 {
				n++
			}
		}
		l.mu.Unlock()
	}
	return n
}

// Emit queues ev, which gets its numbers when it is sent. It fills in the severity, and the ID, the time and the server unless ev has them, as an event of another daemon does. A file-backed sender synchronously persists its queue before waking delivery, so this can wait for disk I/O but never waits for the receiver.
func (s *Sender) Emit(ev protocol.HookEvent) {
	if !s.Wants(ev.Type) {
		return
	}
	switch {
	case s.asking == nil:
	case ev.Asks():
		s.asking.Emit(ev)
		return
	case ev.Important():
		s.urgent.Emit(ev)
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
	ev.Severity, ev.Summary, ev.Sequence = ev.Level(), ev.Describe(), 0
	s.queue = append(s.queue, ev)
	if len(s.queue) > s.size+1 {
		// Without the events that are too old there may be room, and the others still arrive by themselves.
		s.sweepLocked(time.Now(), false)
		if len(s.queue) > s.size+1 {
			s.sweepLocked(time.Now(), true)
		}
	}
	// Persist the first queued event before waking the delivery goroutine. A
	// process can die while its first request is in flight, before deliver has
	// had a failed attempt on which to create the queue file.
	if s.file != "" {
		s.saveLocked()
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Delivery tells how the deliveries go.
func (s *Sender) Delivery() (out protocol.WebhookDelivery) {
	var took []time.Duration
	for _, l := range s.lanes() {
		d, more := l.delivery()
		out.Waiting += d.Waiting
		out.Error = cmp.Or(out.Error, d.Error)
		if d.DeliveredAt != nil && (out.DeliveredAt == nil || d.DeliveredAt.After(*out.DeliveredAt)) {
			out.DeliveredAt = d.DeliveredAt
		}
		took = append(took, more...)
	}
	out.Latency = protocol.NewEventLatency(took)
	return out
}

// Totals counts the events that the receiver took and those that were given up since the daemon started.
func (s *Sender) Totals() (delivered, lost int) {
	for _, l := range s.lanes() {
		l.mu.Lock()
		delivered, lost = delivered+l.delivered, lost+l.lost
		l.mu.Unlock()
	}
	return delivered, lost
}

func (s *Sender) delivery() (out protocol.WebhookDelivery, took []time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out = protocol.WebhookDelivery{Waiting: len(s.queue), Error: s.lastError}
	if !s.deliveredAt.IsZero() {
		at := s.deliveredAt.UTC()
		out.DeliveredAt = &at
	}
	return out, slices.Clone(s.took)
}

// Test posts ev at once and once, past the waiting events and whether or not its type is one to send. It returns the event as sent and the HTTP status of the answer, 0 without one.
func (s *Sender) Test(ctx context.Context, ev protocol.HookEvent) (protocol.HookEvent, int, error) {
	ev.ID, ev.Time, ev.Test = uuid.NewString(), time.Now().UTC(), true
	if ev.ServerID == "" {
		ev.ServerID = s.serverID
	}
	ev.Severity, ev.Summary = ev.Level(), ev.Describe()
	body, err := marshalEventJSON(&ev)
	if err != nil {
		return ev, 0, err
	}
	code, err := s.send(ctx, s.config(), delivery{id: ev.ID, eventType: ev.Type, severity: ev.Severity, body: body})
	if perm, ok := errors.AsType[*backoff.PermanentError](err); ok {
		err = perm.Err
	}
	return ev, code, err
}

// Close takes no more events and gives the queued ones grace to go out. The rest is kept for the next start.
func (s *Sender) Close(grace time.Duration) {
	if s.asking != nil {
		// All lanes get the same time.
		var wg sync.WaitGroup
		wg.Go(func() { s.asking.Close(grace) })
		wg.Go(func() { s.urgent.Close(grace) })
		defer wg.Wait()
	}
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

// sweepLocked takes the waiting events that are too old (expired), or with full all that are not important, out of the queue, where a summary counts them. The event being sent stays.
func (s *Sender) sweepLocked(now time.Time, full bool) {
	old, standing := s.expiredLocked(now)
	if len(old) == 0 && !full {
		return
	}
	s.foldLocked(now, standing, func(i int) bool {
		return old[i] || full && s.queue[i].Backlog == nil && !s.queue[i].Important()
	})
}

// expiredLocked returns which events are only counted now, and which of those say where a wait stands. A question stays until standing answered for it.
func (s *Sender) expiredLocked(now time.Time) (old map[int]bool, standing []int) {
	old, standing = expired(len(s.queue), now, func(i int) (*protocol.HookEvent, bool) { return &s.queue[i], false })
	if s.standing == nil {
		return old, standing
	}
	for i := range old {
		if s.uncheckedLocked(&s.queue[i], now) {
			delete(old, i)
		}
	}
	// What is still open is told as news.
	return old, slices.DeleteFunc(standing, func(i int) bool { return asksIn(&s.queue[i]) })
}

// uncheckedLocked reports whether ev is an old question that standing has still to answer for. After maxAge it is not waited for.
func (s *Sender) uncheckedLocked(ev *protocol.HookEvent, now time.Time) bool {
	return s.standing != nil && asksIn(ev) && ev.Stale(now) && !s.checked[ev.ID] && now.Sub(ev.Time) <= maxAge
}

// checkOld asks standing about the old questions in the queue, once for all of a session. One that is still open is queued as a new event, and the old ones are left to sweepLocked.
func (s *Sender) checkOld(now time.Time) {
	if s.standing == nil {
		return
	}
	last := map[string]protocol.HookEvent{}
	fresh := map[string]bool{}
	s.mu.Lock()
	for i := range s.queue {
		ev := &s.queue[i]
		if ev.Session == nil {
			continue
		}
		if !s.uncheckedLocked(ev, now) {
			fresh[waitKey(ev)] = fresh[waitKey(ev)] || !ev.Stale(now) && ofWait(ev)
			continue
		}
		p := s.passed[ev.ID]
		if p != nil && p.held && now.Before(p.due) {
			continue
		}
		if p != nil && p.unanswered && p.refused >= maxTries {
			// The receiver has it, and would get it every half an hour.
			s.checked[ev.ID] = true
			continue
		}
		if l, ok := last[waitKey(ev)]; !ok || !ev.Time.Before(l.Time) {
			last[waitKey(ev)] = *ev
		}
	}
	s.mu.Unlock()
	for key, ev := range last {
		var next protocol.HookEvent
		// A newer event in the queue tells already how it stands.
		stands := StandingOver
		if !fresh[key] {
			next, stands = s.standing(ev)
		}
		s.mu.Lock()
		for i := range s.queue {
			o := &s.queue[i]
			if o.Session == nil || waitKey(o) != key || !s.uncheckedLocked(o, now) {
				continue
			}
			if stands == StandingUnknown {
				s.passed[o.ID] = &passedBy{due: now.Add(standingRetry), held: true}
				continue
			}
			s.checked[o.ID] = true
		}
		if stands == StandingOpen {
			next.Severity, next.Summary, next.Stream, next.Sequence, next.HostSequence = next.Level(), next.Describe(), "", 0, 0
			s.queue = append(s.queue, next)
		}
		s.mu.Unlock()
	}
}

// foldLocked takes the waiting events that out names out of the queue and counts them. standing are those that say where a wait stands.
func (s *Sender) foldLocked(now time.Time, standing []int, out func(i int) bool) {
	first := 0
	if s.sending {
		first = 1
	}
	backlog, queue := &protocol.HookBacklog{}, make([]protocol.HookEvent, 0, len(s.queue)+1)
	for i := range s.queue {
		if i < first || !out(i) {
			queue = append(queue, s.queue[i])
			continue
		}
		backlog.Add(&s.queue[i])
		delete(s.passed, s.queue[i].ID)
		delete(s.checked, s.queue[i].ID)
	}
	if backlog.Count == 0 {
		return
	}
	noteStanding(backlog, slices.DeleteFunc(standing, func(i int) bool { return i < first }), func(i int) *protocol.HookEvent { return &s.queue[i] })
	s.queue = queue
	if s.parent == nil {
		s.sumUpLocked(backlog, now)
		return
	}
	// The lock of the parent is taken before this one, so next hands it over.
	if s.folded != nil {
		backlog.Add(&protocol.HookEvent{Type: protocol.HookEventsBacklog, Backlog: s.folded})
	}
	s.folded = backlog
	if s.onDisk {
		s.saveLocked()
	}
}

// sumUpLocked puts one summary at the end of the queue, which counts backlog and what an earlier one counts that still waits.
func (s *Sender) sumUpLocked(backlog *protocol.HookBacklog, now time.Time) {
	summarized := false
	queue := make([]protocol.HookEvent, 0, len(s.queue)+1)
	for i := range s.queue {
		if s.queue[i].Backlog == nil || s.sending && i == 0 {
			queue = append(queue, s.queue[i])
			continue
		}
		summarized = true
		backlog.Add(&s.queue[i])
		delete(s.passed, s.queue[i].ID)
	}
	// A new ID each time: the receiver may have an earlier summary although its answer got lost.
	sum := protocol.HookEvent{ID: uuid.NewString(), Type: protocol.HookEventsBacklog, Time: now.UTC(), ServerID: s.serverID, Backlog: backlog}
	sum.Severity, sum.Summary = sum.Level(), sum.Describe()
	s.queue = append(queue, sum)
	if !summarized {
		s.settled = now.Add(backlogSettle)
	}
	if s.onDisk {
		s.saveLocked()
	}
}

// handOver passes what this lane folded to the summary of the parent, or keeps a summary itself when the parent is closed.
func (s *Sender) handOver(backlog *protocol.HookBacklog) {
	p := s.parent
	p.mu.Lock()
	if !p.closed {
		p.sumUpLocked(backlog, time.Now())
		p.mu.Unlock()
		s.wakeParent()
		return
	}
	p.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sumUpLocked(backlog, time.Now())
}

// overtakenLocked counts the events that ev, which was just delivered, makes superfluous: those of its session that the receiver did not take, or that were too old to go first.
func (s *Sender) overtakenLocked(ev *protocol.HookEvent) {
	if !ofWait(ev) {
		return
	}
	now := time.Now()
	s.foldLocked(now, nil, func(i int) bool {
		o := &s.queue[i]
		return (s.passed[o.ID] != nil || o.Stale(now)) && ofWait(o) && waitKey(o) == waitKey(ev) && o.Time.Before(ev.Time) && covers(ev, o)
	})
}

// outdated reports whether ev, which could not be delivered yet, should give way: it got too old, is a summary and more events did, a fresh asking event is waiting, or a more urgent event is now waiting.
func (s *Sender) outdated(ev protocol.HookEvent) bool {
	now := time.Now()
	s.mu.Lock()
	closed := s.closed
	if old, _ := s.expiredLocked(now); old[0] || s.uncheckedLocked(&s.queue[0], now) || ev.Backlog != nil && len(old) > 0 {
		s.mu.Unlock()
		return true
	}
	at := mostUrgent(len(s.queue), now, func(i int) *protocol.HookEvent {
		if s.passed[s.queue[i].ID] != nil {
			return nil
		}
		return &s.queue[i]
	})
	s.mu.Unlock()
	if at > 0 {
		return true
	}
	return ev.Backlog != nil && s.asking != nil && !closed && s.asking.hasWaiting()
}

// dueLocked moves the event to send next to the front of the queue, or returns how long it takes until there is one. Those that let the others by come last.
func (s *Sender) dueLocked(now time.Time) time.Duration {
	at := mostUrgent(len(s.queue), now, func(i int) *protocol.HookEvent {
		if s.passed[s.queue[i].ID] != nil {
			return nil
		}
		return &s.queue[i]
	})
	if at < 0 {
		at = 0
		for i := range s.queue {
			if s.passed[s.queue[i].ID].due.Before(s.passed[s.queue[at].ID].due) {
				at = i
			}
		}
		if wait := s.passed[s.queue[at].ID].due.Sub(now); wait > 0 {
			return wait
		}
	}
	ev := s.queue[at]
	copy(s.queue[1:at+1], s.queue[:at])
	s.queue[0] = ev
	return 0
}

// numberLocked gives the first event its numbers just before it is sent, so that they rise in the order in which the receiver gets the events. One that has them from an earlier attempt keeps them if no other was sent since; otherwise the receiver would take it for a repeated one.
func (s *Sender) numberLocked() {
	if ev := &s.queue[0]; ev.Stream != s.numbers.Stream || ev.Sequence < s.numbers.Sequence || ev.Sequence == 0 {
		s.numbers.next(ev)
		s.saveNumbersLocked()
	}
}

// passBy lets the others by the event being sent, which got no answer or, when it is important, was refused. It returns false for one to give up: it is too old, or the receiver took others after maxTries of its attempts and it is not important, or old and never answered.
func (s *Sender) passBy(err error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ev := &s.queue[0]
	p := s.passed[ev.ID]
	if p == nil {
		p = &passedBy{accepted: s.accepted}
		s.passed[ev.ID] = p
		s.log.Info("event webhook: the receiver did not take an event, so others go first", "event", ev.Type, "id", ev.ID, "severity", ev.Severity, "error", err)
	}
	if s.accepted > p.accepted {
		p.refused++
	}
	_, unanswered := errors.AsType[unansweredError](err)
	p.unanswered = unanswered
	// A receiver that takes long to answer has the event, and would get the same old one all day.
	if time.Since(ev.Time) > maxAge || p.refused >= maxTries && (!ev.Important() || unanswered && ev.Stale(time.Now())) {
		return false
	}
	longest := maxRetryDelay
	if !unanswered && (!ev.Asks() || ev.Stale(time.Now())) {
		longest = maxRefusedDelay
	}
	p.due, p.accepted = time.Now().Add(min(s.retryDelay<<min(p.tries, 10), longest)), s.accepted
	p.tries++
	s.sending = false
	s.saveLocked()
	defer s.wakeParent()
	return true
}

// next waits for the first waiting event. It returns false once the sender is closed and nothing is left to try.
func (s *Sender) next() (protocol.HookEvent, bool) {
	for {
		// One moment for all, so that a question that is kept back does not become due in between.
		now := time.Now()
		s.checkOld(now)
		s.mu.Lock()
		closed := s.closed
		if len(s.queue) > 0 {
			s.sweepLocked(now, false)
		}
		if folded := s.folded; folded != nil {
			s.folded = nil
			s.mu.Unlock()
			s.handOver(folded)
			continue
		}
		if len(s.queue) > 0 {
			if wait := s.dueLocked(now); wait > 0 {
				s.mu.Unlock()
				if closed {
					return protocol.HookEvent{}, false
				}
				t := time.NewTimer(wait)
				select {
				case <-t.C:
				case <-s.wake:
				case <-s.closing:
				}
				t.Stop()
				continue
			}
			ev := s.queue[0]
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
			if ev.Backlog != nil && s.asking != nil && !closed && s.asking.hasWaiting() {
				s.mu.Unlock()
				select {
				case <-s.wake:
				case <-s.closing:
				}
				continue
			}
			s.numberLocked()
			ev, s.sending = s.queue[0], true
			s.mu.Unlock()
			return ev, s.ctx.Err() == nil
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
		important := ev.Important()
		sent := aged(ev, time.Now())
		body, err := marshalEventJSON(&sent)
		var renew func() []byte
		if len(ev.Needs) > 0 {
			renew = func() []byte {
				sent := aged(ev, time.Now())
				b, _ := marshalEventJSON(&sent)
				return b
			}
		}
		if err == nil {
			err = s.deliver(delivery{id: ev.ID, eventType: ev.Type, severity: ev.Severity, body: body, renew: renew, important: important, at: ev.Time, outdated: func() bool { return s.outdated(ev) }})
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
		if _, unanswered := errors.AsType[unansweredError](err); err != nil && body != nil && (unanswered || important) && s.passBy(err) {
			continue
		}
		if err != nil {
			level := slog.LevelWarn
			if important {
				level = slog.LevelError
			}
			s.log.Log(context.Background(), level, "event webhook: event not delivered", "event", ev.Type, "id", ev.ID, "error", err)
		}
		s.mu.Lock()
		if err == nil {
			s.accepted++
		} else {
			s.lost++
		}
		delete(s.passed, ev.ID)
		s.queue[0] = protocol.HookEvent{}
		s.queue, s.sending = s.queue[1:], false
		if err == nil {
			s.overtakenLocked(&ev)
		}
		if s.onDisk {
			s.saveLocked()
		}
		s.mu.Unlock()
		s.wakeParent()
	}
}

// hasWaiting reports whether an event waits that did not let the others by.
func (s *Sender) hasWaiting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue) > len(s.passed)
}

func (s *Sender) wakeParent() {
	if s.parent == nil {
		return
	}
	select {
	case s.parent.wake <- struct{}{}:
	default:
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

// deliver sends d until the receiver takes it, refuses it, gives no answer (unansweredError), answered maxTries times with an error or was out of reach for maxAge.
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
		if _, ok := errors.AsType[unansweredError](err); ok {
			return err
		}
		if code != 0 {
			answers++
		}
		if answers >= maxTries || code != 0 && d.important || code == 0 && time.Since(d.at) > maxAge {
			return err
		}
		if wait == nil {
			// Most deliveries succeed at the first attempt and need none of this.
			wait = backoff.NewExponentialBackOff()
			wait.InitialInterval, wait.MaxInterval = s.retryDelay, s.maxDelay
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
		if d.renew != nil {
			d.body = d.renew()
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
		s.delivered++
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
	var reached atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { reached.Store(true) }})
	sc := &postRequest{hdr: make(http.Header, 7)}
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
	if d.severity != "" {
		sc.vals[4] = d.severity
		hdr["X-Webhook-Severity"] = sc.vals[4:5:5]
	}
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
		if reached.Load() {
			err = unansweredError{err}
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
