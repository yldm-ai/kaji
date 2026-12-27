//go:build !js

package eventhooks

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Follower reads the file of a Receiver and hands each event on once, also over restarts: a second file, the cursor, has the last event that was handed on. Events older than protocol.StaleEventAge come as one summary, unless they are failures.
type Follower struct {
	path, cursor string
	lock         *config.InstanceLock
	seen         seenEvents
	last         string

	file   *os.File
	reader *bufio.Reader
	// offset is where the first line begins that was not read.
	offset int64
}

// FollowedEvent is an event to hand on.
type FollowedEvent struct {
	Event protocol.HookEvent
	// Body is the event as it arrived.
	Body []byte
}

// followCursor is the content of the cursor file.
type followCursor struct {
	// ID is the last event that was handed on or left out; empty before the first.
	ID    string       `json:"id"`
	Hosts []cursorHost `json:"hosts,omitempty"`
}

// cursorHost is the last event of a host, which tells what was handed on when the file no longer has the event ID.
type cursorHost struct {
	Stream   string    `json:"stream"`
	ServerID string    `json:"serverId"`
	Sequence int64     `json:"sequence"`
	Time     time.Time `json:"time"`
}

// OpenFollower goes on after the event in the cursor file. Without that file it begins with what arrives from now on.
func OpenFollower(path, cursor string) (*Follower, error) {
	seen, err := newSeenEvents()
	if err != nil {
		return nil, err
	}
	lock, err := config.LockFile(cursor+".lock", time.Second)
	if err != nil {
		return nil, fmt.Errorf("another reader may be using %s: %w", cursor, err)
	}
	f := &Follower{path: path, cursor: cursor, lock: lock, seen: seen}
	if err := f.resume(); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Close lets another follower use the cursor.
func (f *Follower) Close() {
	if f.file != nil {
		_ = f.file.Close()
		f.file = nil
	}
	f.lock.Release()
}

func (f *Follower) resume() error {
	var c followCursor
	b, err := os.ReadFile(f.cursor)
	first := errors.Is(err, fs.ErrNotExist)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil && !first {
		return fmt.Errorf("read the cursor: %w", err)
	}
	f.last = c.ID
	lines, err := f.read()
	if err != nil {
		return err
	}
	done := 0
	for i, l := range lines {
		if first || l.head.ID == c.ID {
			done = i + 1
		}
	}
	for _, l := range lines[:done] {
		f.seen.note(l.head)
		f.last = l.head.ID
	}
	for _, h := range c.Hosts {
		f.seen.hosts[hostStream{h.Stream, h.ServerID}] = lastEvent{h.Sequence, h.Time}
	}
	if done < len(lines) {
		f.offset = lines[done].offset
	}
	if first {
		// What arrives before the first event is handed on is then not skipped by the next start.
		return f.save()
	}
	return nil
}

type followedLine struct {
	head   eventHead
	body   []byte
	offset int64
}

// read returns the events that were written since the last call. A file that was replaced or cut short is read from its beginning.
func (f *Follower) read() ([]followedLine, error) {
	now, err := os.Stat(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		// Nothing was received yet, or somebody moved the file away and the receiver begins a new one with the next event.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if f.file != nil {
		if info, err := f.file.Stat(); err != nil || !os.SameFile(info, now) {
			// What was written before the move comes first.
			rest, err := f.readOn()
			_ = f.file.Close()
			f.file = nil
			if err != nil || len(rest) > 0 {
				return rest, err
			}
		} else if now.Size() == f.offset {
			return nil, nil
		} else if now.Size() < f.offset {
			f.offset = 0
		}
	}
	if f.file == nil {
		if f.file, err = os.Open(f.path); err != nil {
			return nil, err
		}
		f.offset = 0
	}
	return f.readOn()
}

func (f *Follower) readOn() (out []followedLine, err error) {
	if _, err := f.file.Seek(f.offset, io.SeekStart); err != nil {
		return nil, err
	}
	if f.reader == nil {
		f.reader = bufio.NewReaderSize(f.file, 1<<16)
	} else {
		f.reader.Reset(f.file)
	}
	for {
		line, err := f.reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			// A line without an end is still being written.
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		var l receivedLine
		var head eventHead
		if json.Unmarshal(line, &l) == nil {
			body := []byte(l.Body)
			if json.Unmarshal(body, &head) == nil && head.ID != "" {
				out = append(out, followedLine{head, body, f.offset})
			}
		}
		f.offset += int64(len(line))
	}
}

// Poll hands on what arrived since the last call, a summary of what is too old first. The cursor moves on after each event that emit took; an error of emit ends the follower, whose next start repeats that event.
func (f *Follower) Poll(now time.Time, emit func(FollowedEvent) error) error {
	lines, err := f.read()
	if err != nil || len(lines) == 0 {
		return err
	}
	type kept struct {
		ev     FollowedEvent
		cursor followCursor
	}
	var keep []kept
	backlog := &protocol.HookBacklog{}
	for _, l := range lines {
		_, _, repeated := f.seen.has(l.head)
		f.seen.note(l.head)
		f.last = l.head.ID
		if repeated {
			continue
		}
		ev := protocol.HookEvent{}
		if err := json.Unmarshal(l.body, &ev); err != nil {
			// A newer Kaji may give a field another form. What every event has is enough to hand it on.
			ev = protocol.HookEvent{ID: l.head.ID, Type: l.head.Type, Time: l.head.Time, ServerID: l.head.ServerID}
		}
		if ev.Stale(now) {
			backlog.Add(&ev)
			continue
		}
		keep = append(keep, kept{FollowedEvent{ev, l.body}, f.position()})
	}
	if backlog.Count > 0 {
		ev := protocol.HookEvent{ID: uuid.NewString(), Type: protocol.HookEventsBacklog, Time: now.UTC(), Backlog: backlog}
		ev.Summary = ev.Describe()
		body, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		if err := emit(FollowedEvent{ev, body}); err != nil {
			return err
		}
	}
	for _, k := range keep {
		if err := emit(k.ev); err != nil {
			return err
		}
		if err := f.write(k.cursor); err != nil {
			return err
		}
	}
	return f.save()
}

func (f *Follower) position() followCursor {
	c := followCursor{ID: f.last}
	for key, last := range f.seen.hosts {
		c.Hosts = append(c.Hosts, cursorHost{key.stream, key.serverID, last.sequence, last.at})
	}
	return c
}

func (f *Follower) save() error { return f.write(f.position()) }

func (f *Follower) write(c followCursor) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(f.cursor, b, 0o600)
}
