//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func buildClaudeTranscript(tb testing.TB, turns int, blobSize int) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "session.jsonl")
	f, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	out := bufio.NewWriterSize(f, 128<<10)
	blob := strings.Repeat("abcdef0123456789", blobSize/16)
	fmt.Fprintf(out, `{"type":"summary","summary":"early","leafUuid":"u0"}`+"\n")
	fmt.Fprintf(out, `{"type":"summary","summary":"late","leafUuid":"u%d"}`+"\n", turns-1)
	for i := range turns {
		fmt.Fprintf(out, `{"type":"user","uuid":"u%d","sessionId":"old-session","message":{"role":"user","content":"prompt %d"}}`+"\n", i, i)
		fmt.Fprintf(out, `{"type":"assistant","uuid":"a%d","sessionId":"old-session","message":{"role":"assistant","content":[{"type":"tool_use","id":"t%d","name":"Bash","input":{"command":"go test ./..."}}],"usage":{"input_tokens":12345678901234567}},"costUSD":0.000123}`+"\n", i, i)
		fmt.Fprintf(out, `{"type":"user","uuid":"r%d","sessionId":"old-session","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t%d","content":"<a> & %s"}]}}`+"\n", i, i, blob)
	}
	if err := out.Flush(); err != nil {
		tb.Fatal(err)
	}
	if err := f.Close(); err != nil {
		tb.Fatal(err)
	}
	return path
}

func BenchmarkForkClaudeTranscript(b *testing.B) {
	path := buildClaudeTranscript(b, 40, 16<<10)
	info, err := os.Stat(path)
	if err != nil {
		b.Fatal(err)
	}
	dir := filepath.Dir(path)
	b.SetBytes(info.Size())
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		newID, err := forkClaudeTranscript(path, 2, "prompt 38")
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		_ = os.Remove(filepath.Join(dir, newID+".jsonl"))
		b.StartTimer()
	}
}

func buildKajiModelCatalog(count int) []byte {
	var sb strings.Builder
	sb.Grow(count * 380)
	sb.WriteString(`{"data":[`)
	for i := range count {
		if i > 0 {
			sb.WriteByte(',')
		}
		switch i % 4 {
		case 0:
			fmt.Fprintf(&sb, `{"id":"openrouter/model-%d","display_name":"Model %d","context_length":200000,"architecture":{"input_modalities":["text","image"]},"pricing":{"prompt":"0.000003","completion":"0.000015","input_cache_read":"0.0000003","input_cache_write":"0.00000375","overrides":[{"min_prompt_tokens":128000,"prompt":"0.000006","completion":"0.00003"}]}}`, i, i)
		case 1:
			fmt.Fprintf(&sb, `{"id":"anthropic/model-%d","display_name":"Claude %d","max_input_tokens":200000,"capabilities":{"image_input":{"supported":true}}}`, i, i)
		case 2:
			fmt.Fprintf(&sb, `{"id":"vercel/model-%d","context_window":131072,"modalities":{"input":["text"]},"pricing":{"input":"0.0000005","output":"0.000002","input_tiers":[{"cost":"0.0000005","min":0},{"cost":"0.000001","min":64000}],"output_tiers":[{"cost":"0.000002","min":0},{"cost":"0.000004","min":64000}]}}`, i)
		default:
			fmt.Fprintf(&sb, `{"id":"deepinfra/model-%d","capabilities":{"vision":false},"metadata":{"context_length":163840,"pricing":{"input_tokens":0.5,"output_tokens":2.15,"cache_read_tokens":0.35}}}`, i)
		}
	}
	sb.WriteString(`]}`)
	return []byte(sb.String())
}

func BenchmarkParseKajiList200Models(b *testing.B) {
	raw := buildKajiModelCatalog(200)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		models, err := parseKajiList(raw)
		if err != nil || len(models) != 200 {
			b.Fatalf("parseKajiList = %d, %v", len(models), err)
		}
	}
}

func BenchmarkKajiCallKey(b *testing.B) {
	input := map[string]any{
		"command": "go test -race ./packages/daemon/store",
		"timeout": 60,
		"cwd":     "/workspace/kaji",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if k := kajiCallKey("Bash", input); k == "" {
			b.Fatal("empty key")
		}
	}
}

type benchDiscardSink struct{}

func (benchDiscardSink) OnReasoningDelta(string)                                  {}
func (benchDiscardSink) OnAssistantDelta(string)                                  {}
func (benchDiscardSink) OnToolCallStart(string, string, *protocol.ToolCallDetail) {}
func (benchDiscardSink) OnToolCallUpdate(string, protocol.ToolCallStatus, *protocol.ToolCallDetail) {
}
func (benchDiscardSink) OnTodos([]protocol.TodoItem)   {}
func (benchDiscardSink) OnNotice(string, string)       {}
func (benchDiscardSink) OnUsage(protocol.SessionUsage) {}

func BenchmarkCodexAppServerStream(b *testing.B) {
	if runtime.GOOS == "windows" {
		b.Skip("shell script fixture")
	}
	dir := b.TempDir()
	streamPath := filepath.Join(dir, "notifs.jsonl")
	var sb strings.Builder
	sb.Grow(512 << 10)
	sb.WriteString(`{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}` + "\n")
	sb.WriteString(`{"method":"turn/started","params":{"threadId":"th","turn":{"id":"tu"}}}` + "\n")
	for i := range 2000 {
		fmt.Fprintf(&sb, `{"method":"item/commandExecution/outputDelta","params":{"threadId":"th","itemId":"c1","delta":"building module %d with verbose compiler output line\n","metadata":{"seq":%d,"stream":"stdout"}}}`+"\n", i, i)
		if i%4 == 0 {
			fmt.Fprintf(&sb, `{"method":"thread/tokenUsage/updated","params":{"threadId":"th","turnId":"tu","tokenUsage":{"last":{"inputTokens":%d,"cachedInputTokens":1200,"outputTokens":%d,"totalTokens":%d},"total":{"inputTokens":%d,"cachedInputTokens":1200,"outputTokens":%d,"totalTokens":%d},"modelContextWindow":200000}}}`+"\n", 5000+i, 100+i, 5100+i, 5000+i, 1200+i, 5100+i)
		}
		if i%5 == 0 {
			sb.WriteString(`{"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"tu","itemId":"m1","delta":"token "}}` + "\n")
		}
	}
	sb.WriteString(`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"tu","status":"completed"}}}` + "\n")
	if err := os.WriteFile(streamPath, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	scriptPath := filepath.Join(dir, "fake-codex")
	script := fmt.Sprintf(`#!/bin/sh
while read -r line; do case $line in *'"id"'*) break;; esac; done
echo '{"jsonrpc":"2.0","id":"1","result":{}}'
while read -r line; do case $line in *'"id"'*) break;; esac; done
echo '{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}'
while read -r line; do case $line in *'"id"'*) break;; esac; done
cat %q
while read -r line; do :; done
`, streamPath)
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		b.Fatal(err)
	}
	prov := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: scriptPath})
	cwd := b.TempDir()
	b.SetBytes(int64(sb.Len()))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		res, err := prov.RunTurn(ctx, TurnRequest{SessionID: "bench", Cwd: cwd, Prompt: "hi"}, benchDiscardSink{})
		cancel()
		if err != nil || res.Usage == nil {
			b.Fatalf("RunTurn = %+v, %v", res, err)
		}
	}
}

func TestForkClaudeTranscriptParity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	lines := []string{
		`{"type":"summary","summary":"keep-me","leafUuid":"u1"}`,
		`{"type":"summary","summary":"drop-me","leafUuid":"u3"}`,
		`{"type":"user","uuid":"u1","sessionId":"old","message":{"role":"user","content":"first"}}`,
		`{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":"no session id here <tag>&\"ok\""},"bigInt":9007199254740993,"small":0.000045}`,
		`{"type":"user","uuid":"s1","sessionId":"old","isSidechain":true,"message":{"role":"user","content":"sidechain prompt"}}`,
		`{"type":"user","uuid":"c1","sessionId":"old","isCompactSummary":true,"message":{"role":"user","content":"compact prompt"}}`,
		`raw-non-json-line`,
		`{"type":"user","uuid":"u2","sessionId":"old","message":{"role":"user","content":[{"type":"text","text":"second"},{"type":"text","text":"line"}]}}`,
		`{"type":"user","uuid":"u3","sessionId":"old","message":{"role":"user","content":"third"}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	newID, err := forkClaudeTranscript(path, 2, "second\nline")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, newID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `"keep-me"`) {
		t.Fatalf("expected surviving summary to be kept:\n%s", text)
	}
	if strings.Contains(text, `"drop-me"`) {
		t.Fatalf("expected cut summary to be dropped:\n%s", text)
	}
	if !strings.Contains(text, `raw-non-json-line`) {
		t.Fatalf("expected raw non-json line to be preserved:\n%s", text)
	}
	if !strings.Contains(text, `9007199254740993`) || !strings.Contains(text, `0.000045`) || !strings.Contains(text, `<tag>&`) {
		t.Fatalf("expected numbers and HTML characters to be preserved:\n%s", text)
	}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		if line == "raw-non-json-line" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("invalid json line %q: %v", line, err)
		}
		if sid, ok := obj["sessionId"]; ok && sid != newID {
			t.Fatalf("sessionId was not rewritten: %v", sid)
		}
		if obj["uuid"] == "a1" {
			if _, ok := obj["sessionId"]; ok {
				t.Fatalf("line without sessionId should not gain one: %s", line)
			}
		}
	}
}

func TestParseKajiListPicturesAndEdgeCases(t *testing.T) {
	raw := []byte(`{"data":[
		null,
		{"id":"","display_name":"ignored"},
		{"id":"anth-yes","capabilities":{"image_input":{"supported":true},"vision":false}},
		{"id":"mistral-no","capabilities":{"vision":false},"architecture":{"input_modalities":["image"]}},
		{"id":"or-yes","architecture":{"input_modalities":["text","image"]},"modalities":{"input":["text"]}},
		{"id":"vercel-no","modalities":{"input":["text"]}},
		{"id":"bad-price","pricing":{"prompt":"not-a-number","input":"0.000001","completion":"0.000002"}}
	]}`)
	models, err := parseKajiList(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 5 {
		t.Fatalf("got %d models, want 5", len(models))
	}
	wantPics := []bool{true, false, true, false}
	for i, want := range wantPics {
		if models[i].pictures == nil || *models[i].pictures != want {
			t.Errorf("model %s pictures = %v, want %v", models[i].id, models[i].pictures, want)
		}
	}
	if models[4].price != nil {
		t.Errorf("bad-price should produce nil price, got %+v", models[4].price)
	}
	if _, err := parseKajiList([]byte(`{invalid`)); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	if _, err := parseKajiList([]byte(`{"data":[123]}`)); err == nil {
		t.Fatal("expected error for non-object entry")
	}
}

func TestCodexUnhandledNotificationsAndExecParity(t *testing.T) {
	// Exercise Codex app-server with a mix of unhandled outputDelta notifications, token usage,
	// reasoning/assistant deltas, and turn completion.
	sink := newRowSink()
	lines := []string{
		`{"method":"turn/started","params":{"threadId":"th","turn":{"id":"tu"}}}`,
	}
	for i := range 50 {
		lines = append(lines,
			fmt.Sprintf(`{"method":"item/commandExecution/outputDelta","params":{"threadId":"th","itemId":"c1","delta":"line %d\n"}}`, i),
			`{"method":"thread/tokenUsage/updated","params":{"threadId":"th","turnId":"tu","tokenUsage":{"last":{"inputTokens":100,"cachedInputTokens":20,"outputTokens":10,"totalTokens":110},"total":{"inputTokens":100,"cachedInputTokens":20,"outputTokens":10,"totalTokens":110},"modelContextWindow":200000}}}`,
		)
	}
	lines = append(lines,
		`{"method":"item/reasoning/summaryTextDelta","params":{"threadId":"th","delta":"thinking..."}}`,
		`{"method":"item/agentMessage/delta","params":{"threadId":"th","delta":"final answer"}}`,
	)
	res := runCodexTurn(t, sink, nil, strings.Join(lines, "\n"))
	if res.LastText != "final answer" {
		t.Fatalf("LastText = %q, want %q", res.LastText, "final answer")
	}
	if res.Usage == nil || res.Usage.InputTokens != 80 || res.Usage.CachedInputTokens != 20 || res.Usage.OutputTokens != 10 {
		t.Fatalf("Usage = %+v", res.Usage)
	}
}
