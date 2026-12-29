//go:build !js

package sessioncmd

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkMaskExportedConversation_Clean(b *testing.B) {
	conv := protocol.ExportedConversation{
		Session: protocol.SessionSnapshot{
			ID:       "se-bench-1",
			Provider: "claude",
			Model:    "claude-sonnet-4-5",
			Title:    "Refactor CLI output and audit JSON hot paths",
		},
		Rows: makeRichBenchmarkTimelineRows(200),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := maskExportedConversation(conv)
		if err != nil || len(got.Rows) != 200 {
			b.Fatalf("unexpected: err=%v rows=%d", err, len(got.Rows))
		}
	}
}

func BenchmarkMaskExportedConversation_WithKey(b *testing.B) {
	rows := makeRichBenchmarkTimelineRows(200)
	rows[100].Item.Text += " token=ghp_1234567890abcdefghijklmnopqrstuvwxyz1234"
	conv := protocol.ExportedConversation{
		Session: protocol.SessionSnapshot{
			ID:       "se-bench-2",
			Provider: "claude",
			Model:    "claude-sonnet-4-5",
			Title:    "Debug GitHub token rotation",
		},
		Rows: rows,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := maskExportedConversation(conv)
		if err != nil || strings.Contains(got.Rows[100].Item.Text, "ghp_") {
			b.Fatalf("expected key masked: err=%v", err)
		}
	}
}

func TestMaskExportedConversationParity(t *testing.T) {
	clean := protocol.ExportedConversation{
		Session: protocol.SessionSnapshot{ID: "se-1", Title: "Normal session"},
		Rows: []protocol.TimelineRow{
			{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Hello world"}},
		},
	}
	gotClean, err := maskExportedConversation(clean)
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if gotClean.Session.ID != clean.Session.ID || len(gotClean.Rows) != 1 || gotClean.Rows[0].Item.Text != "Hello world" {
		t.Fatalf("clean mismatch: %+v", gotClean)
	}

	dirty := protocol.ExportedConversation{
		Session: protocol.SessionSnapshot{ID: "se-2", Title: "With key"},
		Rows: []protocol.TimelineRow{
			{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "key=ghp_1234567890abcdefghijklmnopqrstuvwxyz1234"}},
		},
	}
	gotDirty, err := maskExportedConversation(dirty)
	if err != nil {
		t.Fatalf("dirty: %v", err)
	}
	if strings.Contains(gotDirty.Rows[0].Item.Text, "ghp_") || !strings.Contains(gotDirty.Rows[0].Item.Text, protocol.RedactedMarker(protocol.MaskedKey)) {
		t.Fatalf("dirty key not masked: %q", gotDirty.Rows[0].Item.Text)
	}
}
