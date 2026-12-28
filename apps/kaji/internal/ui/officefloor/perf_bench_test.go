package officefloor

import (
	"fmt"
	"strings"
	"testing"
)

func referenceTerminalExcerpt(output string) [4]string {
	var lines [4]string
	if len(output) > 2048 {
		output = output[len(output)-2048:]
	}
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		copy(lines[:], lines[1:])
		lines[3] = strings.Map(func(r rune) rune {
			if r < 32 {
				return ' '
			}
			return r
		}, line[:min(50, len(line))])
	}
	return lines
}

func TestPass10OfficeFloorParity(t *testing.T) {
	cases := []string{
		"",
		"   \n\t\n  ",
		"single line",
		"a\nb\n",
		"1\n2\n3\n4\n5\n",
		"line with\tcontrol\x1b[31mred\x1b[0m\x07bell\nsecond\x01line\n",
		strings.Repeat("ok  github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace 0.123s\n", 80),
		strings.Repeat("日本語テスト文字列とASCII混在ライン確認用テストデータです\x1b[0m\n", 12),
		strings.Repeat("a", 60) + "\n" + strings.Repeat("é", 30) + "\n",
	}
	for i, tc := range cases {
		got := TerminalExcerpt(tc)
		want := referenceTerminalExcerpt(tc)
		if got != want {
			t.Errorf("case %d: TerminalExcerpt = %#v, want %#v", i, got, want)
		}
	}

	f1 := Floor{Accepted: [4]bool{true, false, true, false}}
	if got, want := f1.Progress(), fmt.Sprintf("%d / %d", 2, 4); got != want {
		t.Errorf("Floor.Progress() = %q, want %q", got, want)
	}
	f2 := Floor{Company: true}
	f2.Stages[0] = true
	if got, want := f2.Progress(), fmt.Sprintf("%d / %d", 1, len(f2.Stages)); got != want {
		t.Errorf("Company Floor.Progress() = %q, want %q", got, want)
	}
}

func BenchmarkTerminalExcerpt2048(b *testing.B) {
	output := strings.Repeat("ok  github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace 0.123s\n", 60)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := TerminalExcerpt(output)
		if got[3] == "" {
			b.Fatal("expected excerpt")
		}
	}
}

func BenchmarkTerminalExcerptControl2048(b *testing.B) {
	output := strings.Repeat("\x1b[32mPASS\x1b[0m\tpkg/mod/test\t0.012s\n", 80)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := TerminalExcerpt(output)
		if got[3] == "" {
			b.Fatal("expected excerpt")
		}
	}
}
