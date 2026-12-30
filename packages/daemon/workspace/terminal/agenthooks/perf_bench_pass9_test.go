package agenthooks

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkPass9AgentHooks_Installed(b *testing.B) {
	home := b.TempDir()
	o := Options{HomeDir: home, Env: func(string) string { return "" }}
	path := claudeProvider.ConfigPath(o)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(userClaudeSettings), 0o600); err != nil {
		b.Fatal(err)
	}
	if _, err := claudeProvider.Install(o); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !claudeProvider.Installed(o) {
			b.Fatal("expected installed")
		}
	}
}

func BenchmarkPass9AgentHooks_UpdateConfigNoop(b *testing.B) {
	home := b.TempDir()
	o := Options{HomeDir: home, Env: func(string) string { return "" }}
	path := claudeProvider.ConfigPath(o)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(userClaudeSettings), 0o600); err != nil {
		b.Fatal(err)
	}
	if _, err := claudeProvider.Install(o); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		changed, err := claudeProvider.Install(o)
		if err != nil || changed {
			b.Fatalf("expected noop install: changed=%v err=%v", changed, err)
		}
	}
}

func BenchmarkPass9AgentHooks_IsOwnHookOther(b *testing.B) {
	raw := json.RawMessage(`{"type":"command","command":"afplay done.aiff","timeout":10}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if claudeProvider.isOwnHook(raw) {
			b.Fatal("expected false")
		}
	}
}

func TestPass9AgentHooksMarshalAndObjectParity(t *testing.T) {
	// Verify mustMarshal matches encoding/json with SetEscapeHTML(false),
	// including escapes followed by non-ASCII characters.
	refMarshal := func(v any) []byte {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
		return bytes.TrimRight(b.Bytes(), "\n")
	}
	for _, s := range []string{
		"",
		"plain ascii",
		`quotes "here" and \slash`,
		"html <b>&</b>",
		"newline\nand\ttab",
		"escaped\nfollowed by 日本語",
		"line\u2028sep",
	} {
		got := mustMarshal(s)
		want := refMarshal(s)
		if string(got) != string(want) {
			t.Errorf("mustMarshal(%q) = %s, want %s", s, got, want)
		}
	}

	// Verify object preserves order and works across the index threshold (>8 keys) including update & remove.
	o := &object{}
	for i := 0; i < 15; i++ {
		k := string(rune('a' + i))
		o.set(k, mustMarshal(i))
	}
	o.set("c", mustMarshal(99))
	o.remove("a")
	o.remove("h")
	o.set("z", mustMarshal("end"))
	if string(o.get("c")) != "99" || o.get("a") != nil || o.get("h") != nil || string(o.get("z")) != `"end"` {
		t.Fatalf("unexpected object state: %s", o.marshal())
	}
}
