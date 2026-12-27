//go:build !js

package providers

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkPass9ParsePiJSONLFile(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	var sb strings.Builder
	for i := 0; i < 200; i++ {
		sb.WriteString(`{"type":"session_meta","id":"pi-1","cwd":"/workspace/kaji"}` + "\n")
		fmt.Fprintf(&sb, `{"type":"message","message":{"role":"user","content":[{"type":"text","text":"Check step %d in the build"}]}}`+"\n", i)
		sb.WriteString(`{"type":"tool_result","id":"t1","output":"ok"}` + "\n")
		fmt.Fprintf(&sb, `{"type":"message","message":{"role":"assistant","content":"Completed step %d cleanly."}}`+"\n", i)
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(sb.Len()))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := parsePiJSONLFile(path)
		if err != nil || len(items) != 400 {
			b.Fatalf("parsePiJSONLFile: err=%v len=%d", err, len(items))
		}
	}
}

func BenchmarkPass9ReadCodexSessionMeta(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "rollout-2026-12-27-abc.jsonl")
	var sb strings.Builder
	sb.WriteString(`{"type":"session_meta","payload":{"id":"abc","originator":"codex_cli_rs","cwd":"/workspace/kaji"}}` + "\n")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&sb, `{"type":"event_msg","payload":{"type":"agent_reasoning","text":"thinking step %d %s"}}`+"\n", i, strings.Repeat("x", 400))
	}
	sb.WriteString(`{"type":"event_msg","payload":{"type":"user_message","message":"Refactor the watcher deduplication path and add unit tests"}}` + "\n")
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(sb.Len()))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cwd, title, byKaji := readCodexSessionMeta(path)
		if byKaji || cwd == "" || title == "" {
			b.Fatalf("unexpected meta: cwd=%q title=%q byKaji=%v", cwd, title, byKaji)
		}
	}
}

func BenchmarkPass9FirstAsk_LargePrompt(b *testing.B) {
	prompt := "  Please review this diff and optimize the hot path:\n\n" + strings.Repeat("func example(a, b int) int { return a + b }\n", 400)
	b.SetBytes(int64(len(prompt)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(firstAsk(prompt)) == 0 {
			b.Fatal("empty title")
		}
	}
}

func TestPass9ProvidersFirstAskAndTitleParity(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   \t\n  ", ""},
		{"  <system>ignored</system>", ""},
		{"hello   world\n\tfoo", "hello world foo"},
		{strings.Repeat("a", 72), strings.Repeat("a", 72)},
		{strings.Repeat("a", 73), strings.Repeat("a", 72) + "…"},
		{strings.Repeat("日", 72), strings.Repeat("日", 72)},
		{strings.Repeat("日", 75), strings.Repeat("日", 72) + "…"},
		{"  " + strings.Repeat("word ", 30), strings.Join(strings.Fields(strings.Repeat("word ", 30)), " ")[:72] + "…"},
	} {
		if got := firstAsk(tc.in); got != tc.want {
			t.Errorf("firstAsk(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
