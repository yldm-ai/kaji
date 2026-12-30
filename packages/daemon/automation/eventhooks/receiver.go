//go:build !js

package eventhooks

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/tidwall/gjson"

	"github.com/yldm-ai/kaji/packages/daemon/automation/schedule"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// maxReceived bounds one event. A digest of hundreds of sessions stays far below it.
	maxReceived = 32 << 20
	// rememberedEvents is how many event IDs a receiver keeps, which is months of events.
	rememberedEvents = 100_000
	// ReceiverHeader is in every answer of a Receiver, so that its installer can tell it from another program on the port.
	ReceiverHeader = "Kaji-Event-Receiver"
)

// Receiver takes the events of a webhook and appends each once to a file, one JSON object per line. It answers only after the event is on disk, so an event that it did not keep is sent again. What it has is read from the file at its start.
type Receiver struct {
	path   string
	secret string
	log    *slog.Logger
	lock   *config.InstanceLock

	mu   sync.Mutex
	file *os.File
	seen seenEvents
}

// seenEvents tells repeated events by their ID, summary content, and number.
type seenEvents struct {
	ids *lru.Cache[string, struct{}]
	// backlogs remembers the content of summaries separately from their delivery IDs.
	// A sender intentionally gives a rebuilt summary a new ID after a crash.
	backlogs *lru.Cache[string, struct{}]
	// hosts has the last event of each daemon in each stream of numbers.
	hosts map[hostStream]lastEvent
}

func newSeenEvents() (seenEvents, error) {
	ids, err := lru.New[string, struct{}](rememberedEvents)
	backlogs, backlogErr := lru.New[string, struct{}](rememberedEvents)
	if err == nil {
		err = backlogErr
	}
	return seenEvents{ids: ids, backlogs: backlogs, hosts: map[hostStream]lastEvent{}}, err
}

// has reports whether ev came before, and returns the last event of its host.
func (s seenEvents) has(ev eventHead) (last lastEvent, known, repeated bool) {
	last, known = s.hosts[hostStream{ev.Stream, ev.ServerID}]
	// The time tells a replay from a sender that got older numbers back from a backup.
	replayedBacklog := ev.Backlog != nil && s.backlogs.Contains(backlogKeyParts(ev.ServerID, ev.Backlog))
	return last, known, replayedBacklog || s.ids.Contains(ev.ID) || known && ev.HostSequence <= last.sequence && !ev.Time.After(last.at)
}

type hostStream struct{ stream, serverID string }

type lastEvent struct {
	sequence int64
	at       time.Time
}

// receivedLine is a line of the file. The body is kept as it arrived, so that its signature could be checked again and fields that this version does not know stay.
type receivedLine struct {
	// TS is when the event arrived, in Unix seconds.
	TS   float64 `json:"ts"`
	Body string  `json:"body"`
}

// OpenReceiver starts a receiver that goes on with the file at path. A secret makes it refuse events that are not signed with it.
func OpenReceiver(path, secret string, log *slog.Logger) (*Receiver, error) {
	seen, err := newSeenEvents()
	if err != nil {
		return nil, err
	}
	// Two receivers would not know what the other one wrote.
	lock, err := config.LockFile(path+".lock", time.Second)
	if err != nil {
		return nil, fmt.Errorf("another receiver may be writing to %s: %w", path, err)
	}
	r := &Receiver{path: path, secret: secret, log: log, lock: lock, seen: seen}
	if err = r.open(); err == nil {
		err = r.resume()
	}
	if err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func (r *Receiver) open() error {
	f, err := os.OpenFile(r.path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err == nil {
		r.file = f
	}
	return err
}

// resume reads what the file has, and removes a last line that was cut off: its event was not acknowledged, so it is sent again.
func (r *Receiver) resume() error {
	in := bufio.NewReaderSize(r.file, 1<<20)
	var whole int64
	events := 0
	for {
		line, err := in.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		ev, ok := parseLine(line)
		if ok {
			r.seen.note(ev)
			events++
		}
		if err == nil {
			whole += int64(len(line))
			continue
		}
		switch {
		case len(line) == 0:
		case gjson.ValidBytes(line):
			if _, err := r.file.WriteString("\n"); err != nil {
				return err
			}
		default:
			r.log.Warn("removed a line that was not written to its end", "bytes", len(line))
			if err := r.file.Truncate(whole); err != nil {
				return err
			}
		}
		r.log.Info("events in the file", "file", r.path, "events", events)
		return nil
	}
}

// eventHead is what a receiver needs of an event.
type eventHead struct {
	ID           string                `json:"id"`
	Type         string                `json:"type"`
	Time         time.Time             `json:"time"`
	ServerID     string                `json:"serverId"`
	Stream       string                `json:"stream"`
	HostSequence int64                 `json:"hostSequence"`
	Backlog      *protocol.HookBacklog `json:"backlog,omitempty"`
}

var bodyKeyBytes = []byte(`"body"`)

func parseEventHeadBytes(body []byte) (eventHead, bool) {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return eventHead{}, false
	}
	return parseEventHeadParsed(gjson.ParseBytes(body), body)
}

func parseEventHeadString(bodyStr string, body []byte) (eventHead, bool) {
	if len(bodyStr) == 0 || !gjson.Valid(bodyStr) {
		return eventHead{}, false
	}
	return parseEventHeadParsed(gjson.Parse(bodyStr), body)
}

func parseEventHeadParsed(root gjson.Result, body []byte) (eventHead, bool) {
	if !root.IsObject() {
		return eventHead{}, false
	}
	var ev eventHead
	fallback := false
	root.ForEach(func(k, v gjson.Result) bool {
		switch k.Str {
		case "id":
			if v.Type == gjson.Null {
				return true
			}
			if v.Type != gjson.String {
				fallback = true
				return false
			}
			ev.ID = v.Str
		case "type":
			if v.Type == gjson.Null {
				return true
			}
			if v.Type != gjson.String {
				fallback = true
				return false
			}
			ev.Type = v.Str
		case "time":
			if v.Type == gjson.Null {
				return true
			}
			if v.Type != gjson.String {
				fallback = true
				return false
			}
			ts, err := time.Parse(time.RFC3339Nano, v.Str)
			if err != nil {
				fallback = true
				return false
			}
			ev.Time = ts
		case "serverId":
			if v.Type == gjson.Null {
				return true
			}
			if v.Type != gjson.String {
				fallback = true
				return false
			}
			ev.ServerID = v.Str
		case "stream":
			if v.Type == gjson.Null {
				return true
			}
			if v.Type != gjson.String {
				fallback = true
				return false
			}
			ev.Stream = v.Str
		case "hostSequence":
			if v.Type == gjson.Null {
				return true
			}
			if v.Type != gjson.Number {
				fallback = true
				return false
			}
			ev.HostSequence = v.Int()
		case "backlog":
			if v.Type != gjson.Null {
				fallback = true
				return false
			}
		default:
			if strings.EqualFold(k.Str, "id") ||
				strings.EqualFold(k.Str, "type") ||
				strings.EqualFold(k.Str, "time") ||
				strings.EqualFold(k.Str, "serverId") ||
				strings.EqualFold(k.Str, "stream") ||
				strings.EqualFold(k.Str, "hostSequence") ||
				strings.EqualFold(k.Str, "backlog") {
				fallback = true
				return false
			}
		}
		return true
	})
	if fallback {
		ev = eventHead{}
		if jsonv2.Unmarshal(body, &ev, eventJSONUnmarshalOpts) != nil {
			return eventHead{}, false
		}
	}
	return ev, ev.ID != ""
}

func parseReceivedLine(line []byte) (body []byte, ev eventHead, ok bool) {
	if len(line) == 0 || !gjson.ValidBytes(line) {
		return nil, eventHead{}, false
	}
	// Fast path: extract "body" via gjson.GetBytes without copying the outer line into a string.
	bodyRes := gjson.GetBytes(line, "body")
	if bodyRes.Exists() && bodyRes.Type == gjson.String && bodyRes.Str != "" {
		after := bodyRes.Index + len(bodyRes.Raw)
		if after >= len(line) || !bytes.Contains(line[after:], bodyKeyBytes) {
			body = []byte(bodyRes.Str)
			ev, ok = parseEventHeadString(bodyRes.Str, body)
			return body, ev, ok
		}
	}
	// Fallback for uppercase/duplicate "body" keys or non-string values.
	var l receivedLine
	if jsonv2.Unmarshal(line, &l, eventJSONUnmarshalOpts) != nil || l.Body == "" {
		return nil, eventHead{}, false
	}
	body = []byte(l.Body)
	ev, ok = parseEventHeadString(l.Body, body)
	return body, ev, ok
}

func parseLine(line []byte) (eventHead, bool) {
	_, ev, ok := parseReceivedLine(line)
	return ev, ok
}

// Close lets another receiver take the file.
func (r *Receiver) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
	r.lock.Release()
}

func (r *Receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set(ReceiverHeader, "1")
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "events are sent with POST", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxReceived))
	if _, large := errors.AsType[*http.MaxBytesError](err); large {
		http.Error(w, "the event is too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "the event could not be read", http.StatusRequestTimeout)
		return
	}
	if r.secret != "" {
		if err := schedule.VerifyWebhook(protocol.WebhookPresetGenericHMAC, r.secret, req.Header, body, time.Now()); err != nil {
			http.Error(w, "the signature is missing or wrong", http.StatusUnauthorized)
			return
		}
	}
	var ev eventHead
	if jsonv2.Unmarshal(body, &ev, eventJSONUnmarshalOpts) != nil || ev.ID == "" || ev.Type == "" {
		http.Error(w, "this is no event of Kaji", http.StatusBadRequest)
		return
	}
	if err := r.take(ev, body); err != nil {
		r.log.Error("keep an event", "event", ev.Type, "id", ev.ID, "error", err)
		http.Error(w, "the event could not be kept", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// take writes ev down unless the file has it.
func (r *Receiver) take(ev eventHead, body []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return errors.New("the receiver is stopping")
	}
	last, known, repeated := r.seen.has(ev)
	if repeated {
		// A summary that the sender built again has a number of its own, which the next event follows.
		if ev.HostSequence > last.sequence {
			r.seen.note(ev)
		}
		r.log.Info("left out an event that came before", "event", ev.Type, "id", ev.ID)
		return nil
	}
	if known && ev.HostSequence > last.sequence+1 {
		r.log.Warn("events of a host may be missing; `kaji control status` has its state", "host", ev.ServerID, "after", last.sequence, "next", ev.HostSequence)
	}
	line, err := jsonv2.Marshal(receivedLine{TS: float64(time.Now().UnixMicro()) / 1e6, Body: string(bytes.ToValidUTF8(body, []byte("\uFFFD")))}, eventJSONMarshalOpts)
	if err != nil {
		return err
	}
	if err := r.appendLocked(append(line, '\n')); err != nil {
		return err
	}
	r.seen.note(ev)
	return nil
}

func (s seenEvents) note(ev eventHead) {
	s.ids.Add(ev.ID, struct{}{})
	if ev.Backlog != nil {
		s.backlogs.Add(backlogKeyParts(ev.ServerID, ev.Backlog), struct{}{})
	}
	if ev.Stream == "" || ev.HostSequence == 0 {
		return
	}
	key := hostStream{ev.Stream, ev.ServerID}
	last := s.hosts[key]
	last.sequence = ev.HostSequence
	if ev.Time.After(last.at) {
		last.at = ev.Time
	}
	s.hosts[key] = last
}

// appendLocked writes a line to disk, or leaves the file as it was. A file that somebody moved away is begun again.
func (r *Receiver) appendLocked(line []byte) error {
	info, err := r.file.Stat()
	if err != nil {
		return err
	}
	if now, err := os.Stat(r.path); err != nil || !os.SameFile(info, now) {
		old := r.file
		if err := r.open(); err != nil {
			return err
		}
		_ = old.Close()
		if info, err = r.file.Stat(); err != nil {
			return err
		}
	}
	_, err = r.file.Write(line)
	if err == nil {
		err = r.file.Sync()
	}
	if err != nil {
		return errors.Join(err, r.file.Truncate(info.Size()))
	}
	return nil
}
