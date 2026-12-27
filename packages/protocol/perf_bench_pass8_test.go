package protocol

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

func oneLineBaseline(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:limit-1])) + "…"
}

func clipLineBaseline(text string, limit int) string {
	if len(text) > limit*16 {
		text = strings.ToValidUTF8(text[:limit*16], "")
	}
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:limit-1])) + "…"
}

func plainAgeBaseline(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m < 1:
		return "under 1m"
	case m < 60:
		return fmt.Sprintf("%dm", m)
	case m < 24*60:
		return strings.TrimSuffix(fmt.Sprintf("%dh %dm", m/60, m%60), " 0m")
	}
	h := m / 60
	return strings.TrimSuffix(fmt.Sprintf("%dd %dh", h/24, h%24), " 0h")
}

func TestPass8ProtocolParity(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	// oneLine and clipLine parity
	inputs := []string{
		"",
		"   ",
		"\t\n\r ",
		"hello",
		"hello world",
		"  hello   world  ",
		"line1\n\tline2\r\n  line3",
		"abc de",
		"abcd ef",
		"abcde   ",
		"abcde f",
		"a\x00b\x07c\x7fd",
		"a\u00a0b\u2003c",
		strings.Repeat("ü", 500),
		strings.Repeat("修", 5000),
		strings.Repeat(" ", 6000) + "late",
		"valid prefix " + string([]byte{0xff, 0xfe}) + " suffix",
		strings.Repeat("a", 5000) + string([]byte{0xe4, 0xb8}),
	}
	for _, limit := range []int{1, 4, 5, 10, 80, 200, 280} {
		for _, in := range inputs {
			if got, want := oneLine(in, limit), oneLineBaseline(in, limit); got != want {
				t.Fatalf("oneLine(%q, %d) = %q, want %q", in, limit, got, want)
			}
			if got, want := clipLine(in, limit), clipLineBaseline(in, limit); got != want {
				t.Fatalf("clipLine(%q, %d) = %q, want %q", in, limit, got, want)
			}
		}
	}

	// PlainAge parity
	for _, d := range []time.Duration{
		-5 * time.Minute, 0, 30 * time.Second, time.Minute, 12 * time.Minute,
		59 * time.Minute, time.Hour, 65 * time.Minute, 3*time.Hour + 5*time.Minute,
		24 * time.Hour, 48 * time.Hour, 52 * time.Hour, 1000 * time.Hour,
	} {
		if got, want := PlainAge(d), plainAgeBaseline(d); got != want {
			t.Fatalf("PlainAge(%v) = %q, want %q", d, got, want)
		}
	}

	// SessionProgress.Equal and isEmpty parity against reflect.DeepEqual
	pct40 := 40
	pct40b := 40
	pct50 := 50
	t1 := now
	t2 := now.Add(time.Minute)
	samples := []*SessionProgress{
		nil,
		{},
		{ReportedAt: &t1},
		{Needs: []SessionNeed{}},
		{Phase: PhaseImplementing, Activity: "Coding", Percent: &pct40, Step: 2, Steps: 5, ReportedAt: &t1},
		{Phase: PhaseImplementing, Activity: "Coding", Percent: &pct40b, Step: 2, Steps: 5, ReportedAt: &t1},
		{Phase: PhaseImplementing, Activity: "Coding", Percent: &pct50, Step: 2, Steps: 5, ReportedAt: &t1},
		{Phase: PhaseTesting, Needs: []SessionNeed{{Kind: NeedApproval, Text: "ok", Since: t1}}, Tests: &SessionTestResults{Passed: 10, Failed: 1, Summary: "go test", At: t1}, Todo: &SessionTodoProgress{Done: 2, Total: 4, Current: "Step 3", At: t2}},
		{Phase: PhaseTesting, Needs: []SessionNeed{{Kind: NeedApproval, Text: "ok", Since: t1}}, Tests: &SessionTestResults{Passed: 10, Failed: 1, Summary: "go test", At: t1}, Todo: &SessionTodoProgress{Done: 2, Total: 4, Current: "Step 3", At: t2}},
		{Phase: PhaseTesting, Needs: []SessionNeed{{Kind: NeedApproval, Text: "diff", Since: t1}}, Tests: &SessionTestResults{Passed: 10, Failed: 1, Summary: "go test", At: t1}},
	}
	for i, a := range samples {
		wantEmpty := a == nil || reflect.DeepEqual(*a, SessionProgress{ReportedAt: a.ReportedAt})
		if gotEmpty := a.isEmpty(); gotEmpty != wantEmpty {
			t.Fatalf("sample[%d].isEmpty() = %v, want %v", i, gotEmpty, wantEmpty)
		}
		for j, b := range samples {
			wantEq := a == b || reflect.DeepEqual(a, b)
			if gotEq := a.Equal(b); gotEq != wantEq {
				t.Fatalf("sample[%d].Equal(sample[%d]) = %v, want %v", i, j, gotEq, wantEq)
			}
		}
	}
}

func BenchmarkSessionProgressEqual_Pass8(b *testing.B) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	pct := 60
	mk := func() *SessionProgress {
		p := pct
		t1 := now
		return &SessionProgress{
			Phase:      PhaseImplementing,
			Activity:   "Updating control state persistence",
			Percent:    &p,
			Step:       3,
			Steps:      8,
			Needs:      []SessionNeed{{Kind: NeedApproval, Text: "deploy staging", Since: t1}},
			Tests:      &SessionTestResults{Passed: 120, Failed: 0, Summary: "go test ./...", At: t1},
			ReportedAt: &t1,
			Todo:       &SessionTodoProgress{Done: 3, Total: 8, Current: "Run benchmarks", At: t1},
		}
	}
	a, c := mk(), mk()
	b.Run("Optimized", func(b *testing.B) {
		b.ReportAllocs()
		var ok bool
		for i := 0; i < b.N; i++ {
			ok = a.Equal(c)
		}
		if !ok {
			b.Fatal("expected equal")
		}
	})
	b.Run("Baseline_ReflectDeepEqual", func(b *testing.B) {
		b.ReportAllocs()
		var ok bool
		for i := 0; i < b.N; i++ {
			ok = reflect.DeepEqual(a, c)
		}
		if !ok {
			b.Fatal("expected equal")
		}
	})
}

func BenchmarkOneLineAndClipLine_Pass8(b *testing.B) {
	clean := "Implementing daemon core optimizations for control center and store"
	dirty := "  Fix\n\tthe   control center\r\n  persistence   loop  and  trim  " + strings.Repeat("word ", 60)
	b.Run("oneLine_Clean_Optimized", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = oneLine(clean, maxProgressLine)
		}
	})
	b.Run("oneLine_Clean_Baseline", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = oneLineBaseline(clean, maxProgressLine)
		}
	})
	b.Run("clipLine_Dirty_Optimized", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = clipLine(dirty, maxTaskSummary)
		}
	})
	b.Run("clipLine_Dirty_Baseline", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = clipLineBaseline(dirty, maxTaskSummary)
		}
	})
}

func BenchmarkControlSessionReportComplete_Pass8(b *testing.B) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { return new(now.Add(-d)) }
	tmpl := ControlSessionReport{
		SessionID:      "se-bench-1",
		State:          HookStateRunning,
		Phase:          PhaseImplementing,
		PhaseReported:  true,
		Step:           3,
		Steps:          8,
		Activity:       "Wiring the watcher.",
		ProgressAt:     ago(42 * time.Minute),
		LastActivityAt: ago(5 * time.Minute),
		Needs:          []ControlNeed{{SessionNeed: SessionNeed{Kind: NeedCredentials, Text: "a staging key", Since: *ago(12 * time.Minute)}}},
		PullRequests:   []ControlSessionPullRequest{{Number: 739, State: "open", Checks: ChecksFailed, Conflict: true}},
		Tests:          &SessionTestResults{Passed: 120, Failed: 2, Summary: "go test ./..."},
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r := tmpl
		r.Needs = []ControlNeed{tmpl.Needs[0]}
		r.Complete(now, r.ProgressAt, 10*time.Minute, 30*time.Minute)
		if r.Summary == "" {
			b.Fatal("empty summary")
		}
	}
}
