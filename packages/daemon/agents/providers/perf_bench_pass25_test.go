//go:build !js

package providers

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkPass25ReadClaudeSessionMeta_LargeFirstLine(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	imgBlob := strings.Repeat("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo=", 4096) // ~147 KB base64 payload
	var sb strings.Builder
	sb.WriteString(`{"type":"progress","cwd":"/workspace/kaji","data":{"step":1,"note":"init"}}` + "\n")
	sb.WriteString(`{"type":"user","isMeta":true,"message":{"role":"user","content":"system meta"}}` + "\n")
	fmt.Fprintf(&sb, `{"type":"user","cwd":"/workspace/kaji","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"%s"}},{"type":"text","text":"Optimize daemon hot paths and migrate legacy JSON"}]}}`+"\n", imgBlob)
	sb.WriteString(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Starting profiling pass."}]}}` + "\n")
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(sb.Len()))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		cwd, title, notTheirs := readClaudeSessionMeta(path)
		if cwd != "/workspace/kaji" || title == "" || notTheirs {
			b.Fatalf("unexpected meta: cwd=%q title=%q notTheirs=%v", cwd, title, notTheirs)
		}
	}
}

func BenchmarkPass25ClaudeSessionWriteLine(b *testing.B) {
	s := &claudeSession{stdin: pass25NopWriteCloser{io.Discard}}
	msg := map[string]any{
		"type":       "control_response",
		"request_id": "req-12345678",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": "req-12345678",
			"response":   map[string]any{"behavior": "allow"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s.writeLine(msg)
	}
}

type pass25NopWriteCloser struct{ io.Writer }

func (pass25NopWriteCloser) Close() error { return nil }

func TestPass25ReadClaudeSessionMetaParity(t *testing.T) {
	dir := t.TempDir()
	// Normal session with custom-title
	p1 := filepath.Join(dir, "s1.jsonl")
	content1 := strings.Join([]string{
		`not-json-line`,
		`{"type":"user","isSidechain":true,"cwd":"/ws/a","message":{"role":"user","content":"sidechain"}}`,
		`{"type":"custom-title","customTitle":"Renamed Session"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"hello"}]}}`,
	}, "\n")
	if err := os.WriteFile(p1, []byte(content1), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd, title, notTheirs := readClaudeSessionMeta(p1)
	if cwd != "/ws/a" || title != "Renamed Session" || notTheirs {
		t.Fatalf("s1: got (%q, %q, %v)", cwd, title, notTheirs)
	}

	// SDK entrypoint must be marked notTheirs
	p2 := filepath.Join(dir, "s2.jsonl")
	if err := os.WriteFile(p2, []byte(`{"type":"user","entrypoint":"sdk-ts","cwd":"/ws/b","message":{"role":"user","content":"hi"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd, title, notTheirs = readClaudeSessionMeta(p2)
	if cwd != "" || title != "" || !notTheirs {
		t.Fatalf("s2: got (%q, %q, %v), want empty + notTheirs=true", cwd, title, notTheirs)
	}
}
