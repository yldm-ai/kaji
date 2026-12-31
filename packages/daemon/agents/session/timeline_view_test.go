//go:build !js

package session

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A conversation that grows while it is read shows every entry once.
func TestTimelineViewOfAGrowingConversationHasNoDuplicates(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	add := func(i int) error {
		_, err := mgr.store.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("entry %d", i)})
		return err
	}
	for i := range 1500 {
		if err := add(i); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	done := make(chan struct{})
	wg.Go(func() {
		defer close(done)
		for i := range 1500 {
			if err := add(1500 + i); err != nil {
				t.Error(err)
				return
			}
		}
	})
	check := func() {
		entries, err := mgr.scanEntries(ag.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := 1; i < len(entries); i++ {
			if entries[i].seq <= entries[i-1].seq {
				t.Fatalf("entry #%d follows #%d", entries[i].seq, entries[i-1].seq)
			}
		}
	}
	for growing := true; growing; {
		select {
		case <-done:
			growing = false
		default:
		}
		check()
		check()
		if growing {
			mgr.invalidateTimelineView(ag.ID)
		}
	}
}

// A row that changes while the conversation is read must not stay behind in the cache with its old text.
func TestTimelineViewShowsARowChangedWhileItWasBuilt(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 1500 {
		if _, err := mgr.store.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("entry %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	rows, _, _, err := mgr.store.FetchTimeline(ag.ID, 0, 1, false)
	if err != nil || len(rows) != 1 {
		t.Fatalf("first row = %v, %v", rows, err)
	}
	row := rows[0]
	for i := range 200 {
		mgr.invalidateTimelineView(ag.ID)
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := mgr.scanEntries(ag.ID, nil); err != nil {
				t.Error(err)
			}
		})
		row.Item.Text = fmt.Sprintf("changed %d", i)
		err := mgr.store.UpdateTimelineRow(row)
		mgr.invalidateTimelineView(ag.ID)
		wg.Wait()
		if err != nil {
			t.Fatal(err)
		}
		entries, err := mgr.scanEntries(ag.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := mgr.entryLines(ag.ID, entries, []int{0})
		if err != nil {
			t.Fatal(err)
		}
		if got := lines[row.Sequence]; !strings.Contains(got, row.Item.Text) {
			t.Fatalf("the cache kept %q after the row became %q", got, row.Item.Text)
		}
	}
}

// Conversations that go on after they were read count with all that is kept of them, or the cache would hold far more than it may.
func TestTimelineViewsThatGrowStayWithinTheLimit(t *testing.T) {
	mgr := newOpsTestManager(t)
	line := strings.Repeat("A Line Of A Long Conversation ", 80)
	add := func(ag protocol.SessionSnapshot, rows int) {
		t.Helper()
		for range rows {
			if _, err := mgr.store.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: line}); err != nil {
				t.Fatal(err)
			}
		}
	}
	view := func(ag protocol.SessionSnapshot, needLower bool) {
		t.Helper()
		if _, err := mgr.getTimelineView(ag.ID, ag.Epoch, needLower); err != nil {
			t.Fatal(err)
		}
	}
	held := func() (views, bytes int) {
		c := &mgr.timelineViews
		for _, elem := range c.entries {
			v := elem.Value.(*cachedTimelineView)
			views++
			bytes += v.bytes
		}
		if c.totalBytes != bytes {
			t.Errorf("the cache counts %d bytes for %d views with %d", c.totalBytes, views, bytes)
		}
		return views, bytes
	}
	for range 8 {
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		add(ag, 1)
		view(ag, false)
		add(ag, 1200)
		view(ag, false)
		// A search keeps the lines in lower case too.
		view(ag, true)
	}
	views, bytes := held()
	if bytes > maxCachedTimelineViewBytes || views < 2 {
		t.Errorf("the cache holds %d views with %d bytes, more than %d", views, bytes, maxCachedTimelineViewBytes)
	}
	for id := range mgr.timelineViews.entries {
		mgr.invalidateTimelineView(id)
	}
	held()
}
