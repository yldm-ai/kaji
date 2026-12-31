//go:build !js

package sessioncmd

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass17TimelineDigestCoversAllFields(t *testing.T) {
	// Every exported field of protocol.TimelineItem must either be ignored (checkpoint fields) or handled in digestTimelineItemFast.
	known := map[string]bool{
		// Ignored checkpoint fields:
		"CheckpointRef":    true,
		"EndCheckpointRef": true,
		"TurnDiff":         true,
		// Guarded fallback fields:
		"Attachments": true,
		"Detail":      true,
		"Todos":       true,
		"Stall":       true,
		"Limit":       true,
		"Retry":       true,
		"RemoteStop":  true,
		"RemoteRuns":  true,
		"ChatAnswer":  true,
		"TurnUsage":   true,
		"PluginData":  true,
		"Goal":        true,
		"AutoReview":  true,
		"Compaction":  true,
		"Cancel":      true,
		"Restack":     true,
		"Asked":       true,
		// Directly hashed fields:
		"Type":              true,
		"ID":                true,
		"TurnID":            true,
		"ProviderMessageID": true,
		"Text":              true,
		"CallID":            true,
		"ToolName":          true,
		"ToolStatus":        true,
		"ErrorCode":         true,
		"Repeat":            true,
		"Severity":          true,
		"Handover":          true,
		"FromProvider":      true,
		"ToProvider":        true,
		"TurnDurationMs":    true,
		"TurnToolCalls":     true,
		"TurnModel":         true,
		"Streaming":         true,
		"GoOn":              true,
		"PluginID":          true,
		"Title":             true,
		"VisualID":          true,
		"VisualHeight":      true,
		"Interrupted":       true,
		"SentFor":           true,
		"ByUser":            true,
	}
	rt := reflect.TypeFor[protocol.TimelineItem]()
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		if !known[f.Name] {
			t.Errorf("protocol.TimelineItem field %q is not handled by digestTimelineItemFast; update digestTimelineItemFast and this test", f.Name)
		}
	}
	if n := reflect.TypeFor[protocol.TurnRepeat]().NumField(); n != 2 {
		t.Errorf("protocol.TurnRepeat field count changed to %d; update digestTimelineItemFast", n)
	}
	if n := reflect.TypeFor[protocol.ModelHandover]().NumField(); n != 3 {
		t.Errorf("protocol.ModelHandover field count changed to %d; update digestTimelineItemFast", n)
	}
	if n := reflect.TypeFor[protocol.TimelineRow]().NumField(); n != 6 {
		t.Errorf("protocol.TimelineRow field count changed to %d; update timelineRowNeedsMask", n)
	}
	if n := reflect.TypeFor[protocol.ToolCallDetail]().NumField(); n != 16 {
		t.Errorf("protocol.ToolCallDetail field count changed to %d; update detailNeedsMask", n)
	}
}

func TestPass17MaskExportedConversationParity(t *testing.T) {
	refMask := func(conv protocol.ExportedConversation) (protocol.ExportedConversation, error) {
		raw, err := jsonv2.Marshal(conv, jsonv1.DefaultOptionsV1())
		if err != nil {
			return protocol.ExportedConversation{}, err
		}
		var out protocol.ExportedConversation
		if err := jsonv2.Unmarshal(protocol.MaskKeysBytes(raw), &out, jsonv1.DefaultOptionsV1()); err != nil {
			return protocol.ExportedConversation{}, err
		}
		return out, nil
	}
	key := "ghp_1234567890abcdefghijklmnopqrstuvwxyz1234"
	pem := "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC\n-----END PRIVATE KEY-----"
	cases := []protocol.ExportedConversation{
		{
			Session: protocol.SessionSnapshot{
				ID:     "se-1",
				Title:  "Clean session",
				Labels: map[string]string{"env": "prod"},
			},
			Rows: makeRichBenchmarkTimelineRows(20),
		},
		{
			Session: protocol.SessionSnapshot{
				ID:     "se-2",
				Title:  "Leaked " + key,
				Labels: map[string]string{"tok": key},
			},
			Rows: []protocol.TimelineRow{
				{Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "normal"}},
				{Sequence: 2, Item: protocol.TimelineItem{
					Type: protocol.TimelineToolCall,
					Detail: &protocol.ToolCallDetail{
						Command:  "curl -H " + key,
						Output:   pem,
						RawInput: map[string]any{"secret": key},
					},
				}},
				{Sequence: 3, Item: protocol.TimelineItem{
					Type:       protocol.TimelinePlugin,
					PluginData: map[string]any{"nested": []any{map[string]any{"k": key}}},
				}},
			},
		},
	}
	for i, tc := range cases {
		got, err := maskExportedConversation(tc)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		want, err := refMask(tc)
		if err != nil {
			t.Fatalf("case %d ref: %v", i, err)
		}
		gotJSON, _ := jsonv2.Marshal(got, jsonv1.DefaultOptionsV1())
		wantJSON, _ := jsonv2.Marshal(want, jsonv1.DefaultOptionsV1())
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("case %d mismatch:\ngot:  %s\nwant: %s", i, gotJSON, wantJSON)
		}
	}
}

func TestPass17ChatTextAndToolParity(t *testing.T) {
	// U+4E1B (丛) encodes in UTF-8 as E4 B8 9B (contains byte 0x9b). It must not be corrupted or cause allocations.
	cjk := "丛林测试修复登录模块问题 — ellipsis …\n第二行"
	if got := chatText(cjk); got != cjk {
		t.Fatalf("chatText(cjk) = %q, want %q", got, cjk)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = chatText(cjk) }); allocs != 0 {
		t.Fatalf("chatText(cjk) allocs = %v, want 0", allocs)
	}
	dirty := "a\tb\x1b[31mred\x1b[0m\x07\u009b2J\rc\n"
	if got := chatText(dirty); got != "a bred2Jc\n" {
		t.Fatalf("chatText(dirty) = %q", got)
	}

	// Verify c.tool output matches direct lipgloss.Style.Render.
	c := newChat(nil, protocol.SessionSnapshot{ID: "se-1", Title: "Test", Provider: "claude", Model: "claude-opus-4-6", Mode: "auto", Status: protocol.SessionStatusRunning}, nil)
	c.width = 100
	c.height = 40
	item := &protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ToolName:   "Bash",
		ToolStatus: protocol.ToolCallFailed,
		Detail: &protocol.ToolCallDetail{
			Type:    protocol.ToolDetailShell,
			Command: "go test ./...",
			Output:  "line1\nline2\nline3\nline4\nline5\nline6\n",
		},
	}
	got := c.tool(item)
	wantLine := c.styles.bad.Render("●") + " " + c.styles.title.Render("Bash") + "  go test ./..."
	wantLines := []string{wantLine}
	for _, l := range []string{"line1", "line2", "line3", "line4", "line5", "…"} {
		wantLines = append(wantLines, c.styles.dim.Render(ansi.Truncate("  "+l, c.textWidth(), "…")))
	}
	want := strings.Join(wantLines, "\n")
	if got != want {
		t.Fatalf("c.tool mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func makeBenchSessionSnapshots(n int) []protocol.SessionSnapshot {
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	statuses := []protocol.SessionStatus{
		protocol.SessionStatusRunning,
		protocol.SessionStatusIdle,
		protocol.SessionStatusError,
	}
	out := make([]protocol.SessionSnapshot, n)
	for i := range out {
		out[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%06d", i),
			WorkspaceID: fmt.Sprintf("ws-%04d", i%15),
			Provider:    "claude",
			Model:       "claude-sonnet-4-5",
			Title:       fmt.Sprintf("Optimize module %d", i),
			Status:      statuses[i%len(statuses)],
			Cwd:         fmt.Sprintf("/Users/dev/repo/worktree-%d/pkg", i%15),
			Archived:    i%10 == 0,
			CreatedAt:   base.Add(time.Duration(i) * time.Minute),
			Labels:      map[string]string{"team": "core", "env": "dev"},
		}
	}
	return out
}

func TestPass17FilterSessionsOrder(t *testing.T) {
	list := makeBenchSessionSnapshots(40)
	active := map[string]bool{"ws-0001": true, "ws-0002": true, "ws-0003": true}
	got := filterSessions(list, active, sessionListOptions{cwd: "/Users/dev/repo"}, map[string]string{"team": "core"})
	if len(got) == 0 {
		t.Fatal("expected non-empty filtered sessions")
	}
	// Verify state order and descending CreatedAt within each state.
	for i := 1; i < len(got); i++ {
		rPrev := slices.Index(sessionStates, sessionState(got[i-1]))
		rCur := slices.Index(sessionStates, sessionState(got[i]))
		if rPrev > rCur || (rPrev == rCur && got[i-1].CreatedAt.Before(got[i].CreatedAt)) {
			t.Fatalf("order violation at %d: prev=(%s,%v) cur=(%s,%v)", i, sessionState(got[i-1]), got[i-1].CreatedAt, sessionState(got[i]), got[i].CreatedAt)
		}
	}
}

func BenchmarkChatTextCleanCJK(b *testing.B) {
	s := strings.Repeat("丛林测试：修复登录模块的问题并补充完整的集成测试用例，验证并发场景下的缓存一致性。\n", 8)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := chatText(s); len(out) != len(s) {
			b.Fatalf("unexpected len: %d", len(out))
		}
	}
}

func BenchmarkFilterSessions(b *testing.B) {
	list := makeBenchSessionSnapshots(300)
	active := make(map[string]bool, 15)
	for i := range 15 {
		active[fmt.Sprintf("ws-%04d", i)] = i%3 != 0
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

func BenchmarkSelectRows(b *testing.B) {
	rows := makeRichBenchmarkTimelineRows(500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := selectRows(rows, time.Time{}, " Tools ", 100)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}
