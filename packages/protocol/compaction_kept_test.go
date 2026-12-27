package protocol

import (
	"strings"
	"testing"
)

// A very long summary is cut like any other long text of a row, and the figures beside it stay.
func TestBoundCompactionKept(t *testing.T) {
	item := TimelineItem{Type: TimelineCompaction, Compaction: &CompactionDetail{Trigger: CompactionAuto, Kept: strings.Repeat("a line of the summary\n", TimelineItemBudget/10), BeforeTokens: 182000}}
	got := BoundTimelineItem(item).Compaction
	if n := len(got.Kept); n > TimelineItemBudget || n < TimelineItemBudget/2 || !strings.Contains(got.Kept, "[truncated") || got.BeforeTokens != 182000 {
		t.Fatalf("the row keeps %d bytes of the summary and %d tokens", n, got.BeforeTokens)
	}
}
