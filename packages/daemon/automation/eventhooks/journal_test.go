//go:build !js

package eventhooks

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func openJournal(t *testing.T, path string) *Journal {
	t.Helper()
	j := OpenJournal(path, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(j.Close)
	return j
}

func journalEvent(id string, age time.Duration) protocol.HookEvent {
	return protocol.HookEvent{ID: id, Type: protocol.HookSessionQuestion, Time: time.Now().UTC().Add(-age), ServerID: "srv", Session: &protocol.HookSession{ID: "se-" + id}, State: protocol.HookStateNeedsInput}
}

func journalIDs(t *testing.T, res protocol.ControlEventsResponse) (ids []string) {
	t.Helper()
	for _, e := range res.Events {
		ids = append(ids, headOf(t, e).ID)
	}
	return ids
}

func headOf(t *testing.T, e protocol.ControlJournalEvent) eventHead {
	t.Helper()
	var f Feed
	f.take(protocol.ControlEventsResponse{Events: []protocol.ControlJournalEvent{e}})
	if len(f.lines) != 1 {
		t.Fatalf("event %s has no ID", e.Event)
	}
	return f.lines[0].head
}

func after(res protocol.ControlEventsResponse) protocol.ControlEventsRequest {
	return protocol.ControlEventsRequest{Stream: res.Stream, After: res.After, Since: res.At}
}

// A reader that waits has an event as soon as it happens, not when its wait is over.
func TestJournalPushesToAReaderThatWaits(t *testing.T) {
	j := openJournal(t, filepath.Join(t.TempDir(), "events.jsonl"))
	j.Add(journalEvent("before", 0))
	first := j.Read(t.Context(), protocol.ControlEventsRequest{}, time.Minute)
	if len(first.Events) != 0 || first.Stream == "" {
		t.Fatalf("a first read got %+v", first)
	}
	time.AfterFunc(50*time.Millisecond, func() { j.Add(journalEvent("now", 0)) })
	start := time.Now()
	res := j.Read(t.Context(), after(first), time.Minute)
	if got := journalIDs(t, res); !slices.Equal(got, []string{"now"}) {
		t.Errorf("got %q", got)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %s", took)
	}
	time.AfterFunc(50*time.Millisecond, j.Wake)
	if res := j.Read(t.Context(), after(res), time.Minute); len(res.Events) != 0 {
		t.Errorf("woke up with %q", journalIDs(t, res))
	}
}

func TestJournalGoesOnAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	j := openJournal(t, path)
	j.Add(journalEvent("one", 0))
	read := j.Read(t.Context(), protocol.ControlEventsRequest{}, 0)
	j.Add(journalEvent("two", 0))
	j.Close()
	// The computer went down in the middle of a line.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"stream":"`)
	_ = f.Close()
	j = openJournal(t, path)
	j.Add(journalEvent("three", 0))
	j.Close()
	j = openJournal(t, path)
	res := j.Read(t.Context(), after(read), 0)
	if got := journalIDs(t, res); !slices.Equal(got, []string{"two", "three"}) || res.Missed {
		t.Errorf("got %q, missed %v", got, res.Missed)
	}
	if res = j.Read(t.Context(), after(res), 0); len(res.Events) != 0 {
		t.Errorf("repeated %q", journalIDs(t, res))
	}
}

// A reader that comes from another control computer gets what happened since it left that one, not what this one kept from an earlier time.
func TestJournalOfAnotherControlComputer(t *testing.T) {
	j := openJournal(t, filepath.Join(t.TempDir(), "events.jsonl"))
	j.Add(journalEvent("old", 0))
	j.entries[0].At = time.Now().Add(-time.Hour)
	j.Add(journalEvent("new", 0))
	res := j.Read(t.Context(), protocol.ControlEventsRequest{Stream: "another", After: 900, Since: time.Now()}, time.Minute)
	if got := journalIDs(t, res); !slices.Equal(got, []string{"new"}) {
		t.Errorf("got %q", got)
	}
}

func TestJournalSaysWhatItNoLongerHas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	j := openJournal(t, path)
	first := j.Read(t.Context(), protocol.ControlEventsRequest{}, 0)
	for i := range journalEvents + 5 {
		j.Add(journalEvent(fmt.Sprint(i), 0))
	}
	res := j.Read(t.Context(), after(first), 0)
	if !res.Missed || headOf(t, res.Events[0]).ID != "5" {
		t.Errorf("missed %v, first %s", res.Missed, res.Events[0].Event)
	}
	// One answer is bounded, and the next goes on where it ended.
	n := len(res.Events)
	for len(res.Events) > 0 {
		if res = j.Read(t.Context(), after(res), 0); res.Missed {
			t.Error("missed more")
		}
		n += len(res.Events)
	}
	if n != journalEvents {
		t.Errorf("read %d events", n)
	}
}

// A backlog drains behind what happens now, and neither a restart of the reader nor one in the middle repeats or loses an event.
func TestFeedFollowerDrainsABacklog(t *testing.T) {
	dir := t.TempDir()
	j, cursor := openJournal(t, filepath.Join(dir, "events.jsonl")), filepath.Join(dir, "cursor")
	open := func() (*Follower, func()) {
		feed := &Feed{Ask: func(ctx context.Context, req protocol.ControlEventsRequest) (protocol.ControlEventsResponse, error) {
			return j.Read(ctx, req, time.Minute), ctx.Err()
		}}
		f, err := OpenFeedFollower(feed, cursor)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); feed.Run(ctx) }()
		return f, func() { cancel(); <-done; f.Close() }
	}
	var got []string
	until := func(f *Follower, n int) {
		t.Helper()
		full := fmt.Errorf("enough")
		for deadline := time.Now().Add(10 * time.Second); len(got) < n; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("got only %q", got)
			}
			if err := f.Poll(time.Now(), func(e FollowedEvent) error {
				if len(got) == n {
					return full
				}
				got = append(got, e.Event.ID)
				return nil
			}); err != nil && err != full {
				t.Fatal(err)
			}
		}
	}
	f, end := open()
	for deadline := time.Now().Add(10 * time.Second); f.at == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no position")
		}
		until(f, 0)
		if err := f.Poll(time.Now(), func(FollowedEvent) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	end()
	j.Add(journalEvent("old1", 42*time.Hour))
	j.Add(journalEvent("old2", 42*time.Hour))
	j.Add(journalEvent("new", 0))
	f, end = open()
	until(f, 2)
	end()
	// The two old ones are the summary, and come no more after a restart.
	f, end = open()
	j.Add(journalEvent("last", 0))
	until(f, 3)
	end()
	if got[0] != "new" || strings.HasPrefix(got[1], "old") || got[2] != "last" {
		t.Errorf("got %q", got)
	}
}
