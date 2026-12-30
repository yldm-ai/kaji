//go:build !js

package bots

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass10ChatApprovalsShowable_ASCII(b *testing.B) {
	text := "go test -race ./packages/daemon/automation/bots ./packages/daemon/automation/chatapp\n\nChecking approval formatting and safety rules."
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !showable(protocol.BotConnectorTelegram, text) {
			b.Fatal("expected showable")
		}
	}
}

func BenchmarkPass10ChatApprovalsShowable_FeishuCJK(b *testing.B) {
	text := "请确认执行：go test ./packages/daemon/...（共 12 个包），预计耗时约 30 秒。"
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !showable(protocol.BotConnectorFeishu, text) {
			b.Fatal("expected showable")
		}
	}
}

func BenchmarkPass10ChatApprovalsPermissionText(b *testing.B) {
	req := protocol.SessionPermissionRequest{
		ID:       "perm-1",
		ToolName: "Bash",
		Command:  "go test -count=1 ./packages/daemon/automation/bots",
		Whole:    true,
		Input: map[string]any{
			"command":     "go test -count=1 ./packages/daemon/automation/bots",
			"description": "Run bots unit tests",
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		text, err := permissionText(protocol.BotConnectorTelegram, req)
		if err != nil || text == "" {
			b.Fatalf("unexpected: %q %v", text, err)
		}
	}
}

func BenchmarkPass10ChatCommandsFindModels(b *testing.B) {
	models := make([]protocol.AgentModelDefinition, 50)
	for i := range models {
		models[i] = protocol.AgentModelDefinition{
			Provider:     "claude",
			ID:           fmt.Sprintf("provider-model-v%d-preview", i),
			Label:        fmt.Sprintf("Provider Model V%d Preview", i),
			Aliases:      []string{fmt.Sprintf("m%d", i)},
			IsSelectable: true,
		}
	}
	models[42] = protocol.AgentModelDefinition{
		Provider:     "claude",
		ID:           "claude-opus-4-6",
		Label:        "Claude Opus 4.6",
		Aliases:      []string{"opus", "opus-4.6"},
		IsSelectable: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		found := findModels(models, "opus")
		if len(found) != 1 {
			b.Fatalf("expected 1 match, got %d", len(found))
		}
	}
}

func BenchmarkPass10ChatCommandsTopic(b *testing.B) {
	text := "  Investigate why the daemon websocket reconnect loop drops queued notifications after sleep\nMore details below."
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := chatTopic(text); got == "" {
			b.Fatal("empty topic")
		}
	}
}

func TestPass10ChatApprovalsAndCommandsParity(t *testing.T) {
	if !isPlainToolName("Bash") || !isPlainToolName("mcp.tool_1-a b") {
		t.Fatal("expected valid tool names")
	}
	if isPlainToolName("") || isPlainToolName(strings.Repeat("a", 65)) || isPlainToolName("bad/tool") {
		t.Fatal("expected invalid tool names rejected")
	}
	if !showable(protocol.BotConnectorTelegram, "hello world привет мир") {
		t.Fatal("separate Latin and Cyrillic words should be showable")
	}
	if showable(protocol.BotConnectorTelegram, "helloпривет") {
		t.Fatal("mixed Latin+Cyrillic word must not be showable")
	}
	if showable(protocol.BotConnectorFeishu, "hi <at id=1>user</at>") || showable(protocol.BotConnectorFeishu, "see [a](b)") || showable(protocol.BotConnectorFeishu, "**bold**") {
		t.Fatal("Feishu formatted text must not be showable")
	}
	if !showable(protocol.BotConnectorFeishu, "a < b and c > d") {
		t.Fatal("plain angle brackets should be showable in Feishu")
	}
	q1 := []protocol.SessionQuestionItem{{Header: "H", Question: "Q", Options: []protocol.SessionQuestionOption{{Label: "A", Description: "d"}}}}
	q2 := []protocol.SessionQuestionItem{{Header: "H", Question: "Q", Options: []protocol.SessionQuestionOption{{Label: "A", Description: "d"}}}}
	q3 := []protocol.SessionQuestionItem{{Header: "H", Question: "Q", Options: []protocol.SessionQuestionOption{{Label: "B", Description: "d"}}}}
	if !questionItemsEqual(q1, q2) || questionItemsEqual(q1, q3) {
		t.Fatal("questionItemsEqual mismatch")
	}
	if got := chatTopic("  short line\nsecond"); got != "short line" {
		t.Fatalf("chatTopic short = %q", got)
	}
	longCJK := strings.Repeat("中", 70)
	if got := chatTopic(longCJK); got != strings.Repeat("中", 60)+"…" {
		t.Fatalf("chatTopic CJK = %q", got)
	}
}
