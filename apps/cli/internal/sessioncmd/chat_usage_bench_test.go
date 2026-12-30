//go:build !js

package sessioncmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass19TimelineDigestStreamAndHistoryJSONParity(t *testing.T) {
	// Verify large-text rows deduplicate identically when re-delivered with checkpoint refs, and reprint when changed.
	largeText := strings.Repeat("Investigated the root cause across handlers and updated the cache layer. ", 40)
	var dedupBuf bytes.Buffer
	dtw := newTimelineWriter(&dedupBuf, "", true, false)
	dtw.rememberRows([]protocol.TimelineRow{
		{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "u-1", Text: largeText}},
	})
	dtw.handle(protocol.SessionStreamEvent{
		Type: protocol.StreamTimeline,
		Row: &protocol.TimelineRow{
			Sequence: 1,
			Item:     protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "u-1", Text: largeText, CheckpointRef: "refs/kaji/cp/1"},
		},
	})
	if dedupBuf.Len() != 0 {
		t.Fatalf("large-text remembered row unexpectedly reprinted: %q", dedupBuf.String())
	}
	dtw.handle(protocol.SessionStreamEvent{
		Type: protocol.StreamTimeline,
		Row: &protocol.TimelineRow{
			Sequence: 1,
			Item:     protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "u-1", Text: largeText + "!"},
		},
	})
	if dedupBuf.Len() == 0 {
		t.Fatal("mutated large-text row should have printed")
	}

	// Verify batched writeHistory JSON output is byte-identical to per-row jsonv2.Marshal.
	rows := makeRichBenchmarkTimelineRows(120)
	// Include a non-fast nested row (Todos) and a checkpointed user row to exercise both paths.
	rows = append(rows, protocol.TimelineRow{
		Sequence: 121,
		Item: protocol.TimelineItem{
			Type:  protocol.TimelineTodo,
			Todos: []protocol.TodoItem{{ID: "1", Content: "check parity", Status: "completed"}},
		},
	})
	var got bytes.Buffer
	tw := newTimelineWriter(&got, "", true, false)
	tw.writeHistory(rows)

	var want bytes.Buffer
	for i := range rows {
		b, err := jsonv2.Marshal(&rows[i].Item, jsonv1.DefaultOptionsV1())
		if err != nil {
			t.Fatal(err)
		}
		want.Write(b)
		want.WriteByte('\n')
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatalf("writeHistory JSON mismatch:\ngot len=%d want len=%d", got.Len(), want.Len())
	}
}

func TestPass19UsageHistoryIntervalCacheDSTParity(t *testing.T) {
	origLocal := time.Local
	t.Cleanup(func() { time.Local = origLocal })

	for _, tzName := range []string{"UTC", "America/New_York", "Asia/Tokyo"} {
		loc, err := time.LoadLocation(tzName)
		if err != nil {
			t.Skipf("timezone %s unavailable: %v", tzName, err)
		}
		time.Local = loc
		// Sweep across US DST spring-forward (2026-03-08) and fall-back (2026-11-01) and year boundary.
		bases := []time.Time{
			time.Date(2026, 3, 7, 22, 0, 0, 0, time.UTC),
			time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC),
			time.Date(2025, 12, 31, 20, 0, 0, 0, time.UTC),
		}
		hourKeyFn := usageHistoryKeys["hour"]
		for _, base := range bases {
			for m := 0; m < 60*28; m += 17 {
				ts := base.Add(time.Duration(m) * time.Minute)
				if got, want := formatLocalDateOnly(ts), ts.Local().Format(time.DateOnly); got != want {
					t.Fatalf("tz=%s ts=%v date got %q want %q", tzName, ts, got, want)
				}
				if got, want := hourKeyFn(protocol.UsageHistoryRow{Start: ts}), ts.Local().Format("2006-01-02 15:00"); got != want {
					t.Fatalf("tz=%s ts=%v hour got %q want %q", tzName, ts, got, want)
				}
			}
		}
	}
}

func TestPass19ChatToolTruncateParity(t *testing.T) {
	longCmd := "go test -race -count=1 ./internal/cmdutil ./internal/sessioncmd ./internal/daemoncmd ./internal/welcome -run TestSomethingVeryLong"
	longOut := strings.Repeat("FAIL\tgithub.com/yldm-ai/kaji/apps/cli/internal/sessioncmd: assertion failed at line 12345 with extra diagnostic context\n", 8)
	for _, w := range []int{20, 35, 60, 100} {
		c := newChat(nil, protocol.SessionSnapshot{ID: "se-1", Title: "Test"}, nil)
		c.width = w
		c.height = 40
		c.restyle()
		item := &protocol.TimelineItem{
			Type:       protocol.TimelineToolCall,
			ToolName:   "Bash",
			ToolStatus: protocol.ToolCallFailed,
			Detail: &protocol.ToolCallDetail{
				Type:    protocol.ToolDetailShell,
				Command: longCmd,
				Output:  longOut,
			},
		}
		got := c.tool(item)
		tw := c.textWidth()
		wantHdr := ansi.Truncate(c.styles.bad.Render("●")+" "+c.styles.title.Render("Bash")+"  "+longCmd, tw, "…")
		wantLines := []string{wantHdr}
		for _, l := range failedToolOutputLines(longOut) {
			wantLines = append(wantLines, c.styles.dim.Render(ansi.Truncate("  "+l, tw, "…")))
		}
		want := strings.Join(wantLines, "\n")
		if got != want {
			t.Fatalf("width=%d c.tool mismatch:\ngot:\n%q\nwant:\n%q", w, got, want)
		}
	}
}

func TestPass19ExportRowMaskBatchEdgeCases(t *testing.T) {
	key := "ghp_1234567890abcdefghijklmnopqrstuvwxyz1234"
	rows := []protocol.TimelineRow{
		{
			Sequence: 1,
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				Text:      "clean reply with TurnUsage",
				TurnModel: "claude-sonnet-4-5",
				TurnUsage: &protocol.SessionUsage{InputTokens: 100, OutputTokens: 50, TotalCostUSD: 0.01},
			},
		},
		{
			Sequence: 2,
			Item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				Text:      strings.Repeat("a", 200) + " " + key,
				TurnUsage: &protocol.SessionUsage{InputTokens: 100, OutputTokens: 50},
			},
		},
		{
			Sequence: 3,
			Item: protocol.TimelineItem{
				Type: protocol.TimelineToolCall,
				Detail: &protocol.ToolCallDetail{
					Type:        protocol.ToolDetailShell,
					Command:     strings.Repeat("x", 240),
					Cwd:         strings.Repeat("y", 240),
					Description: "secret=" + key,
				},
			},
		},
		{
			Sequence: 4,
			Item: protocol.TimelineItem{
				Type:     protocol.TimelineModelBackup,
				Handover: &protocol.ModelHandover{FromModel: "a", ToModel: "b", Error: "bad token " + key},
			},
		},
	}
	got, err := maskExportedConversation(protocol.ExportedConversation{
		Session: protocol.SessionSnapshot{ID: "se-1"},
		Rows:    rows,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Rows[0].Item.Text != "clean reply with TurnUsage" {
		t.Fatalf("row 0 altered: %q", got.Rows[0].Item.Text)
	}
	for _, idx := range []int{1, 2, 3} {
		raw, _ := jsonv2.Marshal(got.Rows[idx], jsonv1.DefaultOptionsV1())
		if bytes.Contains(raw, []byte(key)) {
			t.Fatalf("row %d leaked key: %s", idx, raw)
		}
	}
}

func BenchmarkUsageHistoryHourKey(b *testing.B) {
	base := time.Date(2026, 2, 1, 9, 0, 0, 0, time.Local)
	rows := make([]protocol.UsageHistoryRow, 2000)
	for i := range rows {
		rows[i] = protocol.UsageHistoryRow{
			Start:       base.Add(time.Duration(i) * 5 * time.Minute),
			Provider:    "claude",
			Model:       "claude-sonnet-4-5",
			Turns:       1,
			InputTokens: 500,
		}
	}
	history := protocol.UsageHistory{Rows: rows}
	keyFn := usageHistoryKeys["hour"]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if totals := history.Totals(keyFn); len(totals) == 0 {
			b.Fatal("empty totals")
		}
	}
}

func BenchmarkChatTool_LongASCIITruncated(b *testing.B) {
	c := newChat(nil, protocol.SessionSnapshot{ID: "se-1", Title: "Test"}, nil)
	c.width = 80
	c.height = 40
	c.restyle()
	item := &protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ToolName:   "Bash",
		ToolStatus: protocol.ToolCallFailed,
		Detail: &protocol.ToolCallDetail{
			Type:    protocol.ToolDetailShell,
			Command: "go test -race -count=1 ./internal/cmdutil ./internal/sessioncmd ./internal/daemoncmd -run TestVeryLongCommandName",
			Output:  strings.Repeat("FAIL\tgithub.com/yldm-ai/kaji/apps/cli/internal/sessioncmd: assertion failed at line 12345 with extra context\n", 400),
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := c.tool(item); out == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkTimelineDigestLargeText(b *testing.B) {
	item := protocol.TimelineItem{
		Type: protocol.TimelineUserMessage,
		ID:   "msg-large",
		Text: strings.Repeat("Investigated the root cause across handlers and updated the cache layer. ", 40),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := digestTimelineItemFast(&item); !ok {
			b.Fatal("expected fast digest")
		}
	}
}
