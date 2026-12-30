//go:build !js

package eventhooks

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type followerReadScratch struct {
	lineBuf []byte
}

var (
	eventJSONMarshalOpts   = jsonv1.DefaultOptionsV1()
	eventJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
	followerReadPool = sync.Pool{
		New: func() any {
			return &followerReadScratch{}
		},
	}
)

// Follower reads the file of a Receiver, or the events of a Feed, and hands each event on once, also over restarts: a second file, the cursor, has the last event that was handed on. Events older than protocol.StaleEventAge come as one summary, except what a session still waits for (expired), and the most severe come first (mostUrgent).
type Follower struct {
	// Await, if set, returns once the reader took what was handed on before, and whether it had to wait. An event is chosen only then, so that one which arrives meanwhile can still go first.
	Await func() (waited bool, err error)

	path, cursor string
	// feed is read instead of the file at path, if set, and at is the position after what was read of it.
	feed *Feed
	at   *protocol.ControlEventsRequest
	// more says that the feed has later events already, which can end what an old one tells.
	more bool
	lock *config.InstanceLock
	seen seenEvents
	last string

	file   *os.File
	reader *bufio.Reader
	// offset is where the first line begins that was not read.
	offset int64

	// waiting has the events that were read, from the first that is still to hand on, and saved the cursor before them.
	waiting []waitingEvent
	saved   followCursor
	// oldLast says that the last event was important and older than protocol.StaleEventAge, so that a new one of less severity has its turn.
	oldLast bool
	// ahead has the IDs of the cursor file that were handed on before older events.
	ahead map[string]bool
}

// waitingEvent is an event to hand on, or one that was while an older one waits.
type waitingEvent struct {
	ev   FollowedEvent
	done bool
	// counted says that it was only counted in a summary.
	counted bool
	// after is the cursor once this event and all before it were handed on.
	after followCursor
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
	// Ahead are later events that were handed on already.
	Ahead []string `json:"ahead,omitempty"`
	// Backlogs are content identities, because a rebuilt summary has a new ID.
	Backlogs []string `json:"backlogs,omitempty"`
	// Feed is the position in the events of the control computer, for a reader of those.
	Feed *protocol.ControlEventsRequest `json:"feed,omitempty"`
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
	return newFollower(path, cursor, nil)
}

func newFollower(path, cursor string, feed *Feed) (*Follower, error) {
	seen, err := newSeenEvents()
	if err != nil {
		return nil, err
	}
	lock, err := config.LockFile(cursor+".lock", time.Second)
	if err != nil {
		return nil, fmt.Errorf("another reader may be using %s: %w", cursor, err)
	}
	f := &Follower{path: path, cursor: cursor, feed: feed, lock: lock, seen: seen}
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
		err = jsonv2.Unmarshal(b, &c, eventJSONUnmarshalOpts)
	}
	if err != nil && !first {
		return fmt.Errorf("read the cursor: %w", err)
	}
	f.last, f.ahead = c.ID, map[string]bool{}
	for _, id := range c.Ahead {
		f.ahead[id] = true
	}
	for _, key := range c.Backlogs {
		f.seen.backlogs.Add(key, struct{}{})
	}
	if f.feed != nil {
		if c.Feed != nil {
			f.at, f.feed.at = c.Feed, *c.Feed
		}
		f.saved = f.position()
		return nil
	}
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
	f.saved = f.position()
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
	// at is the position after the event in a Feed.
	at *protocol.ControlEventsRequest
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
	sc := followerReadPool.Get().(*followerReadScratch)
	defer func() {
		if cap(sc.lineBuf) > 256<<10 {
			sc.lineBuf = nil
		}
		followerReadPool.Put(sc)
	}()
	for {
		line, err := f.reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			sc.lineBuf = append(sc.lineBuf[:0], line...)
			for errors.Is(err, bufio.ErrBufferFull) {
				var frag []byte
				frag, err = f.reader.ReadSlice('\n')
				sc.lineBuf = append(sc.lineBuf, frag...)
			}
			line = sc.lineBuf
		}
		if errors.Is(err, io.EOF) {
			// A line without an end is still being written.
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if body, head, ok := parseReceivedLine(line); ok {
			if out == nil {
				out = make([]followedLine, 0, 16)
			}
			out = append(out, followedLine{head: head, body: body, offset: f.offset})
		}
		f.offset += int64(len(line))
	}
}

// Poll hands on what arrived since the last call and while it runs: the most severe first, and a summary of what is too old after all that is important. New events that are not important take turns with old questions. The age of an event counts when its turn comes, as emit can take long. The cursor moves on after each event that emit took; an error of emit ends the follower, whose next start repeats that event.
func (f *Follower) Poll(now time.Time, emit func(FollowedEvent) error) error {
	began := time.Now()
	for {
		read, err := f.take()
		if err != nil {
			return err
		}
		if len(f.waiting) == 0 {
			if read {
				return f.save()
			}
			return nil
		}
		if f.Await != nil {
			waited, err := f.Await()
			if err != nil {
				return err
			}
			if waited {
				continue
			}
		}
		ev, handedOn, err := f.choose(now.Add(time.Since(began)))
		if err != nil {
			return err
		}
		if len(handedOn) == 0 {
			// Only old ones wait, and what came after them is still being read.
			return f.save()
		}
		if err := emit(ev); err != nil {
			return err
		}
		for _, i := range handedOn {
			f.waiting[i].done, f.waiting[i].counted = true, ev.Event.Backlog != nil && f.waiting[i].ev.Event.Backlog == nil
		}
		f.settle()
		if err := f.save(); err != nil {
			return err
		}
	}
}

// take reads the new events into waiting, and reports whether there were lines.
func (f *Follower) take() (bool, error) {
	if f.feed != nil {
		return f.takeFeed(), nil
	}
	lines, err := f.read()
	if err != nil {
		return false, err
	}
	f.add(lines)
	return len(lines) > 0, nil
}

// takeFeed is take for the events of the feed, and reports whether the position is another.
func (f *Follower) takeFeed() bool {
	lines, at, more := f.feed.read()
	f.more = more
	f.add(lines)
	if at.Stream == "" || f.at != nil && f.at.Stream == at.Stream && f.at.After == at.After {
		return len(lines) > 0
	}
	f.at = &at
	if len(f.waiting) == 0 {
		// Nothing was left to print, so the next start goes on from here.
		f.saved = f.position()
	}
	return true
}

func (f *Follower) add(lines []followedLine) {
	for _, l := range lines {
		_, _, repeated := f.seen.has(l.head)
		f.seen.note(l.head)
		f.last = l.head.ID
		if l.at != nil {
			f.at = l.at
		}
		w := waitingEvent{done: repeated || f.ahead[l.head.ID], after: f.position()}
		// One that was handed on already can still say that an older one is over.
		ev := protocol.HookEvent{}
		if err := jsonv2.Unmarshal(l.body, &ev, eventJSONUnmarshalOpts); err != nil {
			// A newer Kaji may give a field another form. What every event has is enough to hand it on.
			ev = protocol.HookEvent{ID: l.head.ID, Type: l.head.Type, Time: l.head.Time, ServerID: l.head.ServerID}
			_ = jsonv2.Unmarshal(l.body, &struct{ Severity *string }{&ev.Severity}, eventJSONUnmarshalOpts)
		}
		if ev.Severity == "" {
			ev.Severity = ev.Level()
		}
		w.ev = FollowedEvent{ev, l.body}
		f.waiting = append(f.waiting, w)
	}
	f.settle()
}

// settle moves the cursor over the events at the front that were handed on.
func (f *Follower) settle() {
	for len(f.waiting) > 0 && f.waiting[0].done {
		f.saved = f.waiting[0].after
		delete(f.ahead, f.saved.ID)
		f.waiting[0] = waitingEvent{}
		f.waiting = f.waiting[1:]
	}
}

// choose returns what to hand on next and which of waiting that is, or none when the old ones have to wait for what the feed still reads.
func (f *Follower) choose(now time.Time) (FollowedEvent, []int, error) {
	tooOld := expired(len(f.waiting), now, func(i int) (*protocol.HookEvent, bool) {
		w := &f.waiting[i]
		return &w.ev.Event, w.done && !w.counted
	})
	stale := func(i int) bool {
		ev := &f.waiting[i].ev.Event
		return tooOld[i] || ev.Backlog != nil && !ev.Time.IsZero() && now.Sub(ev.Time) > protocol.StaleEventAge
	}
	var old []int
	next := mostUrgent(len(f.waiting), now, func(i int) *protocol.HookEvent {
		w := &f.waiting[i]
		switch {
		case w.done, f.more && (stale(i) || w.ev.Event.Stale(now)):
			return nil
		case stale(i):
			old = append(old, i)
			return nil
		}
		return &w.ev.Event
	})
	isOld := func(ev *protocol.HookEvent) bool {
		return ev.Important() && now.Sub(ev.Time) > protocol.StaleEventAge
	}
	if next >= 0 && f.oldLast && isOld(&f.waiting[next].ev.Event) {
		// Old questions never expire. New events below them do, and would do so behind many of them.
		if turn := mostUrgent(len(f.waiting), now, func(i int) *protocol.HookEvent {
			w := &f.waiting[i]
			if w.done || w.ev.Event.Important() || stale(i) {
				return nil
			}
			return &w.ev.Event
		}); turn >= 0 {
			f.oldLast = false
			return f.handOn(turn, now)
		}
	}
	f.oldLast = next >= 0 && isOld(&f.waiting[next].ev.Event)
	if next >= 0 && (len(old) == 0 || f.waiting[next].ev.Event.Important()) {
		return f.handOn(next, now)
	}
	if len(old) == 0 {
		return FollowedEvent{}, nil, nil
	}
	backlog := &protocol.HookBacklog{}
	for _, i := range old {
		backlog.Add(&f.waiting[i].ev.Event)
	}
	ev := protocol.HookEvent{ID: uuid.NewString(), Type: protocol.HookEventsBacklog, Time: now.UTC(), Backlog: backlog}
	ev.Severity, ev.Summary = ev.Level(), ev.Describe()
	body, err := jsonv2.Marshal(ev, eventJSONMarshalOpts)
	return FollowedEvent{ev, body}, old, err
}

func (f *Follower) handOn(i int, now time.Time) (FollowedEvent, []int, error) {
	ev, err := agedBody(f.waiting[i].ev, now)
	return ev, []int{i}, err
}

func (f *Follower) position() followCursor {
	c := followCursor{ID: f.last, Feed: f.at}
	for key, last := range f.seen.hosts {
		c.Hosts = append(c.Hosts, cursorHost{key.stream, key.serverID, last.sequence, last.at})
	}
	c.Backlogs = f.seen.backlogs.Keys()
	return c
}

func (f *Follower) save() error {
	c := f.saved
	for i := range f.waiting {
		if f.waiting[i].done {
			c.Ahead = append(c.Ahead, f.waiting[i].after.ID)
		}
	}
	return f.write(c)
}

func (f *Follower) write(c followCursor) error {
	b, err := jsonv2.Marshal(c, eventJSONMarshalOpts)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(f.cursor, b, 0o600)
}
