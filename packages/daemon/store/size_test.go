//go:build !js

package store

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCompactGivesBackWhatDeletedSessionsTook(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := range 12 {
		id := fmt.Sprintf("session-%d", i)
		if _, err := s.SaveSession(protocol.SessionSnapshot{ID: id, Title: id}); err != nil {
			t.Fatal(err)
		}
		for n := range 20 {
			text := fmt.Sprintf("marker%dx%d ", i, n) + strings.Repeat(fmt.Sprintf("word%d%d ", i, n), 400)
			if _, err := s.AppendTimelineRow(id, 0, protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: fmt.Sprintf("%s-%d", id, n), Text: text}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Those that stay lie between those that go, so a renumbered search index would show.
	for i := range 12 {
		if i%3 != 0 {
			if err := s.DeleteSession(fmt.Sprintf("session-%d", i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	before, err := s.Size(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if before.Unused < 256<<10 || before.Conversations == 0 || before.Search == 0 || before.Total < before.Conversations+before.Search+before.Unused {
		t.Fatalf("before: %+v", before)
	}
	if err := s.Compact(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, err := s.Size(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if after.Unused != 0 || after.Total > before.Total-before.Unused {
		t.Fatalf("after: %+v, before: %+v", after, before)
	}
	for i := range 12 {
		id := fmt.Sprintf("session-%d", i)
		hits, _, err := s.SearchText(SearchTextQuery{SessionIDs: []string{id}, Terms: []string{fmt.Sprintf("marker%dx7", i)}, Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		if want := i%3 == 0; want != (len(hits) == 1) || want && !strings.Contains(hits[0].Snippet, fmt.Sprintf("marker%dx7", i)) {
			t.Fatalf("search for session %d after tidying: %+v", i, hits)
		}
	}
	// The connection writes as before.
	if _, err := s.AppendTimelineRow("session-0", 0, protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "later", Text: "afterwards"}); err != nil {
		t.Fatal(err)
	}
}

func TestSizeOfDatabaseInMemory(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Compact(t.Context()); err != nil {
		t.Fatal(err)
	}
	if size, err := s.Size(t.Context()); err != nil || size.Total != 0 {
		t.Fatalf("%+v, %v", size, err)
	}
}

func TestCompactWithConcurrentWrites(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.SaveSession(protocol.SessionSnapshot{ID: "session-0", Title: "session-0"}); err != nil {
		t.Fatal(err)
	}

	var stop atomic.Bool
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for w := range 2 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			items := make([]protocol.TimelineItem, 10)
			for n := 0; !stop.Load(); n++ {
				for i := range items {
					items[i] = protocol.TimelineItem{
						Type: protocol.TimelineUserMessage,
						ID:   fmt.Sprintf("w%d-%d-%d", id, n, i),
						Text: fmt.Sprintf("msg %d %s", n, strings.Repeat("word ", 20)),
					}
				}
				if _, err := s.AppendTimelineRows("session-0", 0, items); err != nil {
					select {
					case errCh <- fmt.Errorf("writer %d: %w", id, err):
					default:
					}
					return
				}
			}
		}(w)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if _, err := s.Size(t.Context()); err != nil {
				select {
				case errCh <- fmt.Errorf("size: %w", err):
				default:
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	var compactErr error
	for i := range 12 {
		if err := s.Compact(t.Context()); err != nil {
			compactErr = fmt.Errorf("compact %d: %w", i, err)
			break
		}
	}
	stop.Store(true)
	wg.Wait()
	close(errCh)

	if compactErr != nil {
		t.Fatal(compactErr)
	}
	for err := range errCh {
		t.Fatal(err)
	}
}
