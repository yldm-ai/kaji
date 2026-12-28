//go:build !js

package sessioncmd

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass10ChatText_CleanASCII(b *testing.B) {
	s := strings.Repeat("Implemented fast zero-allocation encoder and verified parity with encoding/json.\n", 8)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := chatText(s); len(out) != len(s) {
			b.Fatalf("unexpected len: %d", len(out))
		}
	}
}

func BenchmarkPass10ChatLastLines(b *testing.B) {
	s := strings.Repeat("line of live assistant output rendered in terminal chat\n", 200)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := lastLines(s, 20); out == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass10ChatTool_FailedLargeOutput(b *testing.B) {
	c := newChat(nil, protocol.SessionSnapshot{ID: "se-1", Title: "Test"}, nil)
	c.width = 100
	c.height = 40
	item := &protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ToolName:   "Bash",
		ToolStatus: protocol.ToolCallFailed,
		Detail: &protocol.ToolCallDetail{
			Type:    protocol.ToolDetailShell,
			Command: "go test ./...",
			Output:  strings.Repeat("FAIL\tpkg/foo/bar: assertion failed at line 42\n", 400),
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := c.tool(item); out == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass10ChatLiveView_RedrawTick(b *testing.B) {
	c := newChat(nil, protocol.SessionSnapshot{
		ID:       "se-1",
		Title:    "Optimize pass 10",
		Provider: "claude",
		Model:    "claude-opus-4-6",
		Mode:     "auto",
		Status:   protocol.SessionStatusRunning,
	}, nil)
	c.width = 100
	c.height = 40
	c.restyle()
	c.live = []*chatRow{
		{
			seq: 10,
			item: protocol.TimelineItem{
				Type:      protocol.TimelineAssistantMessage,
				Streaming: true,
			},
			text: "## Progress\n\nI inspected the daemon, protocol, client, and CLI hot paths:\n\n- **Server**: fast encoders for `Workspace` and `CheckoutStatus`\n- **Client**: fast decoders verified against `encoding/json`\n- **CLI**: cache live markdown rendering across timer ticks\n\n```go\nfunc fastPath(s string) string { return s }\n```",
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := c.liveView(30); out == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass10ChatStatusAndColors(b *testing.B) {
	now := time.Date(2026, 12, 28, 9, 10, 0, 0, time.UTC)
	started := now.Add(-42 * time.Second)
	c := newChat(nil, protocol.SessionSnapshot{
		ID:            "se-1",
		Title:         "Optimize pass 10",
		Provider:      "claude",
		Model:         "claude-opus-4-6",
		Mode:          "auto",
		Status:        protocol.SessionStatusRunning,
		TurnStartedAt: &started,
	}, nil)
	c.now = func() time.Time { return now }
	c.width = 100
	c.height = 40
	sampleOut := strings.Repeat("Rendered scrollback line without escape downgrades\n", 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if c.status() == "" || chatColors(sampleOut, colorprofile.TrueColor) == "" {
			b.Fatal("empty")
		}
	}
}

func TestPass10ChatViewParity(t *testing.T) {
	if got := chatText("plain ASCII\nsecond line"); got != "plain ASCII\nsecond line" {
		t.Fatalf("chatText clean = %q", got)
	}
	if got := chatText("\x1b[31mred\x1b[0m\t\x07ok\n日本語"); got != "red ok\n日本語" {
		t.Fatalf("chatText dirty = %q", got)
	}
	for _, tc := range []struct {
		s    string
		n    int
		want string
	}{
		{"a\nb\nc", 0, ""},
		{"a\nb\nc", 1, "c"},
		{"a\nb\nc", 2, "b\nc"},
		{"a\nb\nc", 3, "a\nb\nc"},
		{"a\nb\nc", 5, "a\nb\nc"},
		{"a\nb\n", 1, ""},
		{"a\nb\n", 2, "b\n"},
		{"", 3, ""},
	} {
		if got := lastLines(tc.s, tc.n); got != tc.want {
			t.Errorf("lastLines(%q, %d) = %q, want %q", tc.s, tc.n, got, tc.want)
		}
	}
	if got := chatColors("no escapes", colorprofile.NoTTY); got != "no escapes" {
		t.Fatalf("chatColors plain = %q", got)
	}
	if got := chatColors("\x1b[31mred\x1b[0m", colorprofile.TrueColor); got != "\x1b[31mred\x1b[0m" {
		t.Fatalf("chatColors truecolor = %q", got)
	}
	// Verify markdown cache updates when text or width changes.
	c := newChat(nil, protocol.SessionSnapshot{ID: "se-1", Title: "T", Status: protocol.SessionStatusRunning}, nil)
	c.width = 80
	c.height = 40
	c.restyle()
	r := &chatRow{seq: 1, item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Streaming: true}, text: "hello **world**"}
	c.live = []*chatRow{r}
	v1 := c.liveView(20)
	v2 := c.liveView(20)
	if v1 != v2 || !r.hasRendered {
		t.Fatalf("expected cached liveView match: %q vs %q", v1, v2)
	}
	r.text = "changed **text**"
	v3 := c.liveView(20)
	if v3 == v1 {
		t.Fatal("expected cache invalidation on text change")
	}
}
