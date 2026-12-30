//go:build !js

package eventhooks

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// journalAge is how long a Journal keeps an event, which is longer than a weekend's outage of a reader.
	journalAge = 72 * time.Hour
	// journalEvents and journalBytes bound a Journal whatever happens.
	journalEvents = 10_000
	journalBytes  = 64 << 20
	// journalBatch bounds the bodies of one answer, which has at least one event.
	journalBatch = 1 << 20
	// journalSkip is how far the numbers go on after a start. The last events may not have reached the disk before the computer went down, and their numbers must not be used twice.
	journalSkip = 256
	// journalOverlap is how much a reader that comes from another control computer gets again, as the clocks of the two differ.
	journalOverlap = time.Minute
)

// Journal keeps the events of a control center for those who read them there (protocol.MsgControlEventsReq), over restarts. It needs no webhook. Its methods may be called at the same time.
type Journal struct {
	path string
	log  *slog.Logger

	mu     sync.Mutex
	stream string
	last   int64
	// trimmed is the number of the newest event that is no longer kept.
	trimmed int64
	entries []journalEntry
	bytes   int
	file    *os.File
	// lines counts the lines of the file, which has the events that were trimmed until it is written anew.
	lines  int
	closed bool
	// news is closed, and replaced, when an event arrives or Wake is called.
	news   chan struct{}
	readAt time.Time
}

// journalEntry is a line of the file.
type journalEntry struct {
	Stream   string          `json:"stream"`
	Sequence int64           `json:"sequence"`
	At       time.Time       `json:"at"`
	Body     json.RawMessage `json:"body"`
}

// OpenJournal goes on with the file at path. What cannot be read of it is left out.
func OpenJournal(path string, log *slog.Logger) *Journal {
	j := &Journal{path: path, log: log, news: make(chan struct{})}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn("control events: read the journal", "error", err)
	}
	in := bufio.NewReader(bytes.NewReader(b))
	for {
		line, err := in.ReadBytes('\n')
		var e journalEntry
		if jsonv2.Unmarshal(line, &e, eventJSONUnmarshalOpts) == nil && e.Stream != "" && e.Sequence > j.last {
			if j.stream == "" {
				j.trimmed = e.Sequence - 1
			}
			j.stream, j.last = e.Stream, e.Sequence
			j.entries, j.bytes = append(j.entries, e), j.bytes+len(e.Body)
		}
		if err != nil {
			break
		}
	}
	if j.stream == "" {
		j.stream = uuid.NewString()
	} else {
		j.last += journalSkip
	}
	j.trimLocked(time.Now())
	// A line that was cut off must not take the next one with it.
	j.rewriteLocked()
	return j
}

// Add keeps ev, which has its ID, time and server, and hands it to those who wait for it.
func (j *Journal) Add(ev protocol.HookEvent) {
	ev.Severity, ev.Summary = ev.Level(), ev.Describe()
	body, err := jsonv2.Marshal(ev, eventJSONMarshalOpts)
	if err != nil {
		j.log.Error("control events: keep an event", "event", ev.Type, "error", err)
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return
	}
	now := time.Now().UTC()
	j.last++
	e := journalEntry{j.stream, j.last, now, body}
	j.entries, j.bytes = append(j.entries, e), j.bytes+len(body)
	j.trimLocked(now)
	if j.file == nil || j.lines >= 2*len(j.entries)+journalSkip {
		j.rewriteLocked()
	} else if line, err := jsonv2.Marshal(e, eventJSONMarshalOpts); err != nil {
		j.log.Error("control events: keep an event", "event", ev.Type, "error", err)
	} else if _, err := j.file.Write(append(line, '\n')); err != nil {
		// The next event writes the whole file again.
		j.log.Warn("control events: write the journal", "error", err)
		j.closeFileLocked()
	} else {
		j.lines++
	}
	j.wakeLocked()
}

func (j *Journal) trimLocked(now time.Time) {
	n := 0
	for n < len(j.entries) && (len(j.entries)-n > journalEvents || j.bytes > journalBytes || now.Sub(j.entries[n].At) > journalAge) {
		j.bytes -= len(j.entries[n].Body)
		j.trimmed = j.entries[n].Sequence
		n++
	}
	j.entries = slices.Delete(j.entries, 0, n)
}

// rewriteLocked writes the file anew with what is kept.
func (j *Journal) rewriteLocked() {
	j.closeFileLocked()
	var out bytes.Buffer
	out.Grow(j.bytes + len(j.entries)*128)
	enc := jsontext.NewEncoder(&out, eventJSONMarshalOpts)
	for _, e := range j.entries {
		if err := jsonv2.MarshalEncode(enc, e); err != nil {
			j.log.Warn("control events: write the journal", "error", err)
			return
		}
	}
	err := config.WriteFileAtomic(j.path, out.Bytes(), 0o600)
	if err == nil {
		j.file, err = os.OpenFile(j.path, os.O_WRONLY|os.O_APPEND, 0o600)
	}
	if err != nil {
		j.log.Warn("control events: write the journal", "error", err)
		return
	}
	j.lines = len(j.entries)
}

func (j *Journal) closeFileLocked() {
	if j.file != nil {
		_ = j.file.Close()
		j.file = nil
	}
}

func (j *Journal) wakeLocked() {
	close(j.news)
	j.news = make(chan struct{})
}

// Wake has every waiting Read answer now, as when the control moved.
func (j *Journal) Wake() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.wakeLocked()
}

// Close ends the journal and everyone who waits.
func (j *Journal) Close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.closed {
		j.closed = true
		j.closeFileLocked()
		j.wakeLocked()
	}
}

// ReadSince reports whether somebody has read here within d.
func (j *Journal) ReadSince(d time.Duration) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return !j.readAt.IsZero() && time.Since(j.readAt) < d
}

// Read returns the events after the position of req. When there are none, it waits for the first one for up to wait, and then returns none. A first reader gets the position to go on from.
func (j *Journal) Read(ctx context.Context, req protocol.ControlEventsRequest, wait time.Duration) protocol.ControlEventsResponse {
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for waited := false; ; waited = true {
		j.mu.Lock()
		j.readAt = time.Now()
		res := j.readLocked(req)
		news := j.news
		closed := j.closed
		j.mu.Unlock()
		// Another stream, or a first read, has a position to tell even without events.
		if waited || closed || wait <= 0 || len(res.Events) > 0 || res.Missed || res.Stream != req.Stream {
			return res
		}
		select {
		case <-news:
		case <-timeout.C:
		case <-ctx.Done():
		}
	}
}

func (j *Journal) readLocked(req protocol.ControlEventsRequest) protocol.ControlEventsResponse {
	res := protocol.ControlEventsResponse{Stream: j.stream, After: j.last, At: time.Now().UTC()}
	first := 0
	switch {
	case req.Stream == j.stream && req.After <= j.last:
		res.Missed = req.After < j.trimmed
		for first < len(j.entries) && j.entries[first].Sequence <= req.After {
			first++
		}
	case req.Since.IsZero():
		return res
	default:
		// The reader comes from another control computer, or from a journal that is gone.
		since := req.Since.Add(-journalOverlap)
		for first < len(j.entries) && j.entries[first].At.Before(since) {
			first++
		}
	}
	size := 0
	for _, e := range j.entries[first:] {
		if size += len(e.Body); size > journalBatch && len(res.Events) > 0 {
			res.More = true
			res.After, res.At = res.Events[len(res.Events)-1].Sequence, res.Events[len(res.Events)-1].At
			break
		}
		res.Events = append(res.Events, protocol.ControlJournalEvent{Sequence: e.Sequence, At: e.At, Event: e.Body})
	}
	return res
}
