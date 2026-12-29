//go:build !js

package mcpdirectory

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func BenchmarkMcpDirectory_SearchParse30(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"servers":[`)
	for i := range 30 {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"server":{"name":"io.github.org/server-%02d","title":"Server %02d Tools","description":"Provides structured access to service %02d with typed endpoints and workspace helpers.","version":"1.2.%d","repository":{"url":"https://github.com/org/server-%02d"},"remotes":[{"type":"streamable-http","url":"https://mcp-%02d.example.com/mcp"}]},"_meta":{"io.modelcontextprotocol.registry/official":{"status":"active"}}}`, i, i, i, i, i, i)
	}
	sb.WriteString(`],"metadata":{"nextCursor":"cursor-next-30"}}`)
	payload := sb.String()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	c := &Client{URL: srv.URL}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := c.Search(ctx, "server", "")
		if err != nil || len(got.Entries) != 30 {
			b.Fatalf("Search = %d, %v", len(got.Entries), err)
		}
	}
}

func BenchmarkMcpDirectory_Clean(b *testing.B) {
	cleanASCII := "Provides structured access to workspace tools and typed endpoints."
	messy := "  Reads\n\tyour   notes\u202e  and  \r\n formats   them   cleanly  "
	longText := strings.Repeat("Provides structured access to workspace tools. ", 10)

	b.Run("CleanASCII", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := clean(cleanASCII, 300); got != cleanASCII {
				b.Fatalf("got=%q", got)
			}
		}
	})
	b.Run("Messy", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := clean(messy, 300); got == "" {
				b.Fatal("empty")
			}
		}
	})
	b.Run("Truncated", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := clean(longText, 100); len(got) == 0 {
				b.Fatal("empty")
			}
		}
	})
}

func TestCleanParity(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"", 10, ""},
		{"   \t\n  ", 10, ""},
		{"hello world", 11, "hello world"},
		{"hello world", 10, "hello worl…"},
		{"ab cd", 3, "ab…"},
		{"ab cd", 4, "ab c…"},
		{"ab c", 4, "ab c"},
		{"ab   ", 2, "ab"},
		{"Notes\u202e evil", 100, "Notes evil"},
		{"a\x00b\t\nc", 100, "ab c"},
		{"  你好\n世界  ", 3, "你好…"},
		{"  你好\n世界  ", 4, "你好 世…"},
		{"  你好\n世界  ", 5, "你好 世界"},
		{"abc", 0, "…"},
		{"   ", 0, ""},
	}
	for _, tc := range cases {
		if got := clean(tc.in, tc.n); got != tc.want {
			t.Errorf("clean(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}
