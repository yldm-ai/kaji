package flow

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPublicationStatus(t *testing.T) {
	now := time.Date(2030, time.April, 1, 0, 0, 0, 0, time.UTC)
	p := &protocol.BoardPublication{PlannedAt: "2030-04-01T09:00:00+09:00"}
	if publicationStatus(nil, now) != unscheduled || publicationStatus(p, now.Add(-time.Second)) != planned || publicationStatus(p, now) != dueNow {
		t.Fatal("wrong status at the publication deadline")
	}
	p.LiveURL = "https://example.org/news"
	if publicationStatus(p, now) != published {
		t.Fatal("published story still shown as due")
	}
}

func TestPublicationCSV(t *testing.T) {
	cards := []protocol.BoardCard{
		{Title: "新品, April", Publication: &protocol.BoardPublication{Channel: "@weekly", Views: "0", Assets: "https://example.org/a\nhttps://example.org/b", LiveURL: "https://example.org/story", Notes: "  =1+2"}},
		{Title: "+Draft"},
	}
	data, err := publicationCSV(cards, [9]string{"Title", "Status"}, func(p *protocol.BoardPublication) string {
		if p == nil {
			return "Draft"
		}
		return "Published"
	})
	if err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 || len(records[0]) != 9 || records[0][0] != "Title" || records[1][0] != cards[0].Title || records[1][1] != "Published" || records[1][2] != "'@weekly" || records[1][4] != cards[0].Publication.Assets || records[1][6] != "0" || records[1][7] != "" || !strings.HasPrefix(records[1][8], "'") || records[2][0] != "'+Draft" || records[2][1] != "Draft" {
		t.Fatalf("unexpected CSV: %q", records)
	}
}

func TestPublicationMerge(t *testing.T) {
	base := protocol.BoardPublication{Channel: "Weekly", LiveURL: "https://example.org/a", Views: "15"}
	mine, theirs := base, base
	mine.Notes = "Keep the chart"
	theirs.Views = "21"
	got, ok := mergePublication(&base, &mine, &theirs)
	if !ok || got.Views != "21" || got.Notes != mine.Notes || mine.Views != "15" || theirs.Notes != "" {
		t.Fatalf("lost independent changes: %+v", got)
	}
	theirs.Notes = "Remove the chart"
	if _, ok := mergePublication(&base, &mine, &theirs); ok {
		t.Fatal("overwrote a competing edit")
	}
	mine.Notes = theirs.Notes
	if _, ok := mergePublication(&base, &mine, &theirs); !ok {
		t.Fatal("identical edits conflicted")
	}
	mine.LiveURL = "https://example.org/b"
	if _, ok := mergePublication(&base, &mine, &theirs); ok {
		t.Fatal("attributed measurements to a different publication")
	}
	if _, ok := mergePublication(&base, nil, &theirs); ok {
		t.Fatal("deleted an updated plan")
	}
	if _, ok := mergePublication(&base, &mine, nil); ok {
		t.Fatal("restored a deleted plan")
	}
	if _, ok := mergePublication(nil, &mine, &theirs); ok {
		t.Fatal("replaced a newly created plan")
	}
}
