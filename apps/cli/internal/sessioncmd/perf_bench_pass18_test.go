//go:build !js

package sessioncmd

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass18SelectRowsParity(t *testing.T) {
	refSelect := func(rows []protocol.TimelineRow, since time.Time, filter string, tail int) []protocol.TimelineRow {
		normFilter := strings.ToLower(strings.TrimSpace(filter))
		if since.IsZero() && normFilter == "" {
			if tail >= 0 && len(rows) > tail {
				return rows[len(rows)-tail:]
			}
			return rows
		}
		var out []protocol.TimelineRow
		for i := range rows {
			r := &rows[i]
			if !since.IsZero() && r.Timestamp.Before(since) {
				continue
			}
			if normFilter != "" && !matchesNormalizedTimelineFilter(&r.Item, normFilter) {
				continue
			}
			out = append(out, *r)
		}
		if tail >= 0 && len(out) > tail {
			out = out[len(out)-tail:]
		}
		return out
	}

	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	rows := makeRichBenchmarkTimelineRows(350)
	for i := range rows {
		rows[i].Timestamp = base.Add(time.Duration(i) * time.Second)
	}

	for _, since := range []time.Time{{}, base.Add(120 * time.Second), base.Add(999 * time.Second)} {
		for _, filter := range []string{"", "tools", " Tools ", "TEXT", "errors", "nomatch"} {
			for _, tail := range []int{-1, 0, 1, 5, 100, 300, 500} {
				got := selectRows(rows, since, filter, tail)
				want := refSelect(rows, since, filter, tail)
				if len(got) != len(want) {
					t.Fatalf("since=%v filter=%q tail=%d: len=%d want=%d", since, filter, tail, len(got), len(want))
				}
				for i := range got {
					if got[i].Sequence != want[i].Sequence {
						t.Fatalf("since=%v filter=%q tail=%d idx=%d: seq=%d want=%d", since, filter, tail, i, got[i].Sequence, want[i].Sequence)
					}
				}
			}
		}
	}
}

func TestPass18IsSameOrDescendantParity(t *testing.T) {
	refSameOrDesc := func(root, path string) bool {
		if filepath.Separator == '/' && (len(root) >= 3 && root[1] == ':' && (root[2] == '\\' || root[2] == '/')) {
			root = strings.ReplaceAll(root, `\`, "/")
			path = strings.ReplaceAll(path, `\`, "/")
		}
		root = filepath.Clean(root)
		path = filepath.Clean(path)
		rel, err := filepath.Rel(root, path)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}

	pairs := [][2]string{
		{"/Users/dev/repo", "/Users/dev/repo"},
		{"/Users/dev/repo", "/Users/dev/repo/pkg/a"},
		{"/Users/dev/repo", "/Users/dev/repo2/pkg"},
		{"/Users/dev/repo", "/Users/other/repo"},
		{"/Users/dev/repo", "/Users/dev/repo/sub/../pkg"},
		{"/Users/dev/repo", "/Users/dev/repo/.."},
		{"/Users/dev/repo", "/Users/dev/repo//sub/"},
		{"/", "/Users/dev/repo"},
		{"/", "/"},
		{"/a/b", "/a/b/."},
		{"rel/dir", "rel/dir/child"},
		{"rel/dir", "rel/other"},
		{`C:\Users\dev`, `C:\Users\dev\repo`},
		{`C:\Users\dev`, `C:\Users\other`},
	}
	for _, p := range pairs {
		got := isSameOrDescendant(p[0], p[1])
		want := refSameOrDesc(p[0], p[1])
		if got != want {
			t.Errorf("isSameOrDescendant(%q, %q) = %v, want %v", p[0], p[1], got, want)
		}
	}
}

func TestPass18ChatViewStatusAndUTF8Parity(t *testing.T) {
	// Verify c.status() formats elapsed turn durations identically to time.Duration.String() for all boundary durations.
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	for _, secs := range []int64{1, 9, 10, 59, 60, 61, 3599, 3600, 3661, 86400} {
		d := time.Duration(secs) * time.Second
		st := now.Add(-d)
		ch := newChat(nil, protocol.SessionSnapshot{
			ID:            "se-1",
			Provider:      "claude",
			Model:         "claude-opus-4-6",
			Mode:          "auto",
			Status:        protocol.SessionStatusRunning,
			TurnStartedAt: &st,
		}, nil)
		ch.now = func() time.Time { return now }
		ch.width = 120
		ch.restyle()
		got := ch.status()
		wantSub := "working " + d.String()
		if !strings.Contains(got, wantSub) {
			t.Errorf("status(%v) = %q, want substring %q", d, got, wantSub)
		}
	}

	// Verify chatText handles valid 3-byte CJK, 4-byte emoji, raw 0x9b, and C1 control bytes identically.
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"丛林テスト한국어🚀\n第二行", "丛林テスト한국어🚀\n第二行"},
		{"a\x9b31mb", "ab"},
		{"a\xc2\x9b31mb", "a31mb"},
		{"a\x07b\tc", "ab c"},
	} {
		if got := chatText(tc.in); got != tc.want {
			t.Errorf("chatText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Verify View() with live reasoning caching, live assistant markdown, notice, and queued messages.
	started := now.Add(-125 * time.Second)
	c := newChat(nil, protocol.SessionSnapshot{
		ID:            "se-1",
		Title:         "Pass 18 view test",
		Provider:      "claude",
		Model:         "claude-opus-4-6",
		Mode:          "auto",
		Status:        protocol.SessionStatusRunning,
		TurnStartedAt: &started,
		QueuedMessages: []protocol.QueuedMessage{
			{ID: "q-1", Text: "follow-up check"},
		},
	}, nil)
	c.now = func() time.Time { return now }
	c.width = 100
	c.height = 40
	c.started = true
	c.notice = "reconnecting"
	c.restyle()
	c.live = []*chatRow{
		{seq: 1, item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Streaming: true}, text: "Checking cache behavior across frames"},
		{seq: 2, item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Streaming: true}, text: "## Summary\n\nAll checks passed."},
	}
	v1 := c.View()
	v2 := c.View()
	if v1.Content != v2.Content {
		t.Fatalf("View() not deterministic across cached ticks:\n%q\nvs\n%q", v1.Content, v2.Content)
	}
	if !strings.Contains(v1.Content, "working 2m5s") || !strings.Contains(v1.Content, "Waits: follow-up check") {
		t.Fatalf("View() missing expected status/queue:\n%s", v1.Content)
	}
	if v1.Cursor == nil || v1.Cursor.Y <= 0 {
		t.Fatalf("unexpected cursor: %+v", v1.Cursor)
	}
	// Mutating reasoning text invalidates the cache.
	c.live[0].text = "Updated reasoning text"
	v3 := c.View()
	if v3.Content == v1.Content || !strings.Contains(v3.Content, "Updated reasoning text") {
		t.Fatalf("expected reasoning cache invalidation:\n%s", v3.Content)
	}
}

func BenchmarkChatViewRedrawTick(b *testing.B) {
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	started := now.Add(-42 * time.Second)
	c := newChat(nil, protocol.SessionSnapshot{
		ID:            "se-1",
		Title:         "Optimize CLI pass 18",
		Provider:      "claude",
		Model:         "claude-opus-4-6",
		Mode:          "auto",
		Status:        protocol.SessionStatusRunning,
		TurnStartedAt: &started,
	}, nil)
	c.now = func() time.Time { return now }
	c.width = 100
	c.height = 40
	c.started = true
	c.restyle()
	c.live = []*chatRow{
		{
			seq:  9,
			item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Streaming: true},
			text: "Inspecting profiling results and comparing allocation profiles across CLI packages before running A/B benchmarks.",
		},
		{
			seq:  10,
			item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Streaming: true},
			text: "## Progress\n\n- **YAML**: direct `yaml.Node` builder\n- **Chat**: cached reasoning & single-builder View",
		},
	}
	// Warm caches (steady-state redraw tick).
	_ = c.View()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := c.View(); v.Content == "" {
			b.Fatal("empty view")
		}
	}
}

func BenchmarkFilterSessionsMixedPaths(b *testing.B) {
	list := makeBenchSessionSnapshots(300)
	for i := range list {
		if i%3 != 0 {
			list[i].Cwd = fmt.Sprintf("/Users/other/project-%d/worktree", i%20)
		}
	}
	active := make(map[string]bool, 15)
	for i := range 15 {
		active[fmt.Sprintf("ws-%04d", i)] = true
	}
	opts := sessionListOptions{cwd: "/Users/dev/repo"}
	labels := map[string]string{"team": "core"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := filterSessions(list, active, opts, labels)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}
