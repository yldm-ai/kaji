//go:build !js

package agentworker

import (
	"encoding/json"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkEntryBatchMixedMarshalUnmarshal64(b *testing.B) {
	batch := make([]entry, 64)
	for i := range batch {
		if i == 15 || i == 47 {
			batch[i] = entry{
				Seq:    uint64(i + 1),
				Kind:   kindToolStart,
				TurnID: "turn-01234567",
				extra: &entryExtra{
					CallID: "call-123",
					Tool:   "Bash",
					Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."},
				},
			}
			continue
		}
		batch[i] = entry{
			Seq:    uint64(i + 1),
			Kind:   kindAssistant,
			TurnID: "turn-01234567",
			Text:   "token_chunk_with\nnewline \"quote\" and plain prose ",
		}
	}
	wireBatch := entryBatch(batch)
	b.Run("WireBatchMarshal", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			raw, err := json.Marshal(wireBatch)
			if err != nil || len(raw) == 0 {
				b.Fatal(err)
			}
		}
	})
	wireRaw, err := json.Marshal(wireBatch)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("WireBatchUnmarshal", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var out entryBatch
			if err := json.Unmarshal(wireRaw, &out); err != nil || len(out) != len(batch) {
				b.Fatalf("wire unmarshal: len=%d err=%v", len(out), err)
			}
		}
	})
}
