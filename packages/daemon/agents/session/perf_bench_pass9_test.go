//go:build !js

package session

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func BenchmarkPass9UpdateOrder_Uncontended(b *testing.B) {
	var o updateOrder
	var count int
	send := func() { count++ }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		o.update("se-1", int64(i+1), send)
	}
	if count != b.N {
		b.Fatalf("count=%d want %d", count, b.N)
	}
}

func BenchmarkPass9UpdateOrder_Contended(b *testing.B) {
	var o updateOrder
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var wg sync.WaitGroup
		wg.Add(4)
		base := int64(i * 4)
		for g := 0; g < 4; g++ {
			seq := base + int64(g+1)
			go func() {
				defer wg.Done()
				o.update("se-contended", seq, func() {})
			}()
		}
		wg.Wait()
	}
}

func BenchmarkPass9LastRunes_Large(b *testing.B) {
	large := strings.Repeat("The daemon processed 42 timeline items and updated the cache.\n", 800)
	b.SetBytes(int64(len(large)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := lastRunes(large, suggestReplyRunes)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass9LastRunes_Small(b *testing.B) {
	small := "All tests passed! Ready to open the PR whenever you are."
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := lastRunes(small, suggestReplyRunes)
		if out != small {
			b.Fatal("mismatch")
		}
	}
}

func BenchmarkPass9ShownOutput_Clean(b *testing.B) {
	clean := strings.Repeat("ok  \tgithub.com/yldm-ai/kaji/packages/daemon/agents/session\t0.812s\n", 100)
	b.SetBytes(int64(len(clean)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(shownOutput(clean)) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass9ShownOutput_ANSIAndCR(b *testing.B) {
	raw := strings.Repeat("\x1b[32mBuilding\x1b[0m 10%\r\x1b[32mBuilding\x1b[0m 100%\r\n", 100)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(shownOutput(raw)) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass9ReadFileEnd(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "bg.log")
	data := []byte(strings.Repeat("line of background command output for benchmark\n", 2000))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(backgroundOutputBytes)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, cut, err := readFileEnd(path, backgroundOutputBytes)
		if err != nil || !cut || len(out) != backgroundOutputBytes {
			b.Fatalf("readFileEnd: err=%v cut=%v len=%d", err, cut, len(out))
		}
	}
}

func TestPass9SessionHelpersParity(t *testing.T) {
	// lastRunes edge cases.
	for _, tc := range []struct {
		in    string
		limit int
		want  string
	}{
		{"", 5, ""},
		{"  hello  ", 5, "hello"},
		{"abcdef", 3, "…def"},
		{"日本語テスト", 3, "…テスト"},
		{"  日本語  ", 3, "日本語"},
		{" " + strings.Repeat("a", 9) + "続け", 3, "…a続け"},
	} {
		if got := lastRunes(tc.in, tc.limit); got != tc.want {
			t.Errorf("lastRunes(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
		}
	}

	// shownOutput edge cases including trailing newlines, CR overwrite, ANSI, invalid UTF-8.
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"plain text\nline 2\n", "plain text\nline 2\n"},
		{"\x1b[32mok\x1b[0m\r\n10%\r60%\r100%\ndone\n", "ok\n100%\ndone\n"},
		{"a\rb\rc", "c"},
		{"a\r\r\n", "a\n"},
		{"bad\xffutf8\r\nok", "badutf8\nok"},
		{"日本語\nテスト\n", "日本語\nテスト\n"},
	} {
		if got := shownOutput(tc.in); got != tc.want {
			t.Errorf("shownOutput(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
