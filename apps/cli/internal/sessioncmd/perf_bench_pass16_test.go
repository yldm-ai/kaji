//go:build !js

package sessioncmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkWriteUsage(b *testing.B) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snaps := []protocol.UsageSnapshot{
		{
			Provider:    "claude",
			Label:       "Claude Code",
			Status:      "ok",
			UsedPercent: 42.5,
			CostUSD:     18.425,
			Sessions:    14,
			Plan:        "Max 20x",
			FetchedAt:   now.Add(-2 * time.Minute),
			Metrics: []protocol.UsageMetric{
				{Label: "5-hour window", UsedPercent: 35.2, ResetAt: now.Add(2*time.Hour + 15*time.Minute).Format(time.RFC3339)},
				{Label: "7-day window", UsedPercent: 42.5, ResetAt: now.Add(72 * time.Hour).Format(time.RFC3339)},
			},
		},
		{
			Provider:    "codex",
			Label:       "Codex CLI",
			Status:      "ok",
			UsedPercent: 18.0,
			CostUSD:     4.12,
			CostUnknown: true,
			Sessions:    6,
			Plan:        "Pro",
			FetchedAt:   now.Add(-1 * time.Minute),
			Metrics: []protocol.UsageMetric{
				{Label: "5-hour window", UsedPercent: 18.0, ResetAt: now.Add(4 * time.Hour).Format(time.RFC3339)},
				{Label: "weekly limit", UsedPercent: 11.4, ResetAt: now.Add(110 * time.Hour).Format(time.RFC3339)},
			},
		},
	}
	var buf bytes.Buffer
	buf.Grow(2048)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		writeUsage(&buf, snaps, now)
	}
}

func TestPass16FailedToolOutputLinesParity(t *testing.T) {
	ref := func(raw string) []string {
		out := strings.TrimSpace(chatText(raw))
		if out == "" {
			return nil
		}
		lines := strings.SplitN(out, "\n", 6)
		if len(lines) > 5 {
			lines[5] = "…"
		}
		return lines
	}
	cases := []string{
		"",
		"   \t\r\n  ",
		"\x07\x00\x7f",
		"single line",
		"  leading\tspaces  \n",
		"l1\nl2\nl3\nl4\nl5",
		"l1\nl2\nl3\nl4\nl5\n   \t\n  ",
		"l1\nl2\nl3\nl4\nl5\nl6\nl7",
		strings.Repeat("FAIL\tpkg/foo/bar: assertion failed\n", 50),
		"\x1b[31mred\x1b[0m\nl2\nl3\nl4\nl5\nl6",
		"\u00a0unicode space\nline2",
	}
	for i, tc := range cases {
		got, want := failedToolOutputLines(tc), ref(tc)
		if strings.Join(got, "|") != strings.Join(want, "|") || len(got) != len(want) {
			t.Errorf("case %d (%q): got %#v want %#v", i, tc, got, want)
		}
	}
}
