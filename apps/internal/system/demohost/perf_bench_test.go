package demohost

import (
	"testing"
)

func TestPass21DemoHostParity(t *testing.T) {
	h := New("zh_CN")
	if h.w.host != languages["zh-Hans"].host {
		t.Fatalf("wordsFor(zh_CN) = %q, want %q", h.w.host, languages["zh-Hans"].host)
	}
	if got := wordsFor("ja-JP").host; got != languages["ja"].host {
		t.Fatalf("wordsFor(ja-JP) = %q, want %q", got, languages["ja"].host)
	}
	if got := wordsFor("fr-FR").host; got != languages["en"].host {
		t.Fatalf("wordsFor(fr-FR) = %q, want %q", got, languages["en"].host)
	}

	c1, c2 := changes(), changes()
	if len(c1) != 2 || len(c2) != 2 || c1[0].NewContent != c2[0].NewContent {
		t.Fatalf("changes mismatch: %+v vs %+v", c1, c2)
	}
	// Mutating the returned slice must not affect subsequent calls.
	c1[0].Path = "mutated"
	if changes()[0].Path != "session.go" {
		t.Fatal("changes() returned shared mutable backing slice")
	}

	entries := h.list("/demo/calendar-fix-login", "SESSION")
	if len(entries) != 2 {
		t.Fatalf("list filtered = %d entries, want 2", len(entries))
	}
	if f, ok := h.read("/demo/calendar-fix-login", "./session.go"); !ok || f.Path != "session.go" {
		t.Fatalf("read failed: %+v, %v", f, ok)
	}
	if !asks("workspace.list_files.request") || !asks("workspace.files.request") || !asks("fetch_workspaces") || !asks("session.status") || asks("session.delete") {
		t.Fatal("asks() classification mismatch")
	}
}

func BenchmarkChanges(b *testing.B) {
	b.ReportAllocs()
	var n int
	for range b.N {
		n += len(changes())
	}
	if n == 0 {
		b.Fatal("empty")
	}
}

func BenchmarkFilesListAndRead(b *testing.B) {
	h := New("en")
	b.ReportAllocs()
	b.ResetTimer()
	var n int
	for range b.N {
		n += len(h.list("/demo/calendar-fix-login", "session"))
		if f, ok := h.read("/demo/calendar-fix-login", "session.go"); ok {
			n += len(f.Content)
		}
	}
	if n == 0 {
		b.Fatal("empty")
	}
}

func BenchmarkAsksAndWordsFor(b *testing.B) {
	kinds := []string{"workspace.status.request", "session.get_info", "session.delete", "fetch_all"}
	locales := []string{"en-US", "zh_CN", "ja-JP", "de-DE"}
	b.ReportAllocs()
	var hits int
	for i := range b.N {
		if asks(kinds[i%len(kinds)]) {
			hits++
		}
		if wordsFor(locales[i%len(locales)]).host != "" {
			hits++
		}
	}
	if hits == 0 {
		b.Fatal("zero")
	}
}
