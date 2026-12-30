//go:build !js

package cmdutil

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass17PlainTextAndColorsOnlyParity(t *testing.T) {
	refPlain := func(s string) string {
		if strings.IndexByte(s, '\x1b') >= 0 || strings.IndexByte(s, 0xc2) >= 0 {
			s = ansi.Strip(s)
		}
		return strings.Map(func(r rune) rune {
			if drives(r) {
				return -1
			}
			return r
		}, s)
	}
	refColors := func(s string) string {
		var b strings.Builder
		var state byte
		for s != "" {
			seq, width, n, next := ansi.DecodeSequence(s, state, nil)
			if n <= 0 {
				break
			}
			state, s = next, s[n:]
			switch {
			case width > 0, seq == "\n", seq == "\t":
				b.WriteString(seq)
			case len(seq) >= 3 && seq[0] == '\x1b' && seq[1] == '[' && seq[len(seq)-1] == 'm' && isSGRParams(seq[2:len(seq)-1]):
				b.WriteString(seq)
			case !hasDrives(seq):
				b.WriteString(seq)
			}
		}
		return b.String()
	}

	cases := []string{
		"",
		"plain ASCII text\twith tab\nand newline",
		"修复登录模块问题，验证中文与 emoji 🚀 组合 e\u0301",
		hostile,
		"\x1b[1;32mPASS\x1b[0m pkg/foo \x1b[2m(0.12s)\x1b[0m\r\n",
		"\x1b[38;5;208morange\x1b[0m \x1b]0;window title\x07after\x1b[2K\x00\x7f",
		"\u009b31mstill text\x1b[?25l字é",
		"prefix\x1b[31unterminated",
		"prefix\x1b]0;unterminated",
		"\x00\x01\x07\x08\x0b\x0c\r\x1f\x7f\u0080\u0085\u009f",
	}
	for i, tc := range cases {
		if got, want := PlainText(tc), refPlain(tc); got != want {
			t.Errorf("PlainText case %d (%q): got %q want %q", i, tc, got, want)
		}
		if got, want := colorsOnly(tc), refColors(tc); got != want {
			t.Errorf("colorsOnly case %d (%q): got %q want %q", i, tc, got, want)
		}
	}
}

func TestPass17VisibleParity(t *testing.T) {
	refVisible := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if r == '\n' || unicode.IsGraphic(r) {
				b.WriteRune(r)
				continue
			}
			fmt.Fprintf(&b, "<U+%04X>", r)
		}
		return b.String()
	}
	cases := []string{
		"",
		"plain ASCII\nline 2",
		"中文与日文テスト — ellipsis … emoji 🚀\nline 2",
		"tab\there\x1b[31mred\x1b[0m\r\n\x00\x7f",
		"zero-width\u200bspace and\u009bc1 and\U000E0001tag",
	}
	for i, tc := range cases {
		if got, want := Visible(tc), refVisible(tc); got != want {
			t.Errorf("Visible case %d (%q): got %q want %q", i, tc, got, want)
		}
	}
}

func TestPass17QuietEmbeddedStructParity(t *testing.T) {
	type embeddedListed struct {
		protocol.SessionSnapshot
		State string `json:"state"`
	}
	sessions := makeBenchmarkSessions(10)
	list := make([]embeddedListed, len(sessions))
	want := make([]string, len(sessions))
	for i, s := range sessions {
		list[i] = embeddedListed{SessionSnapshot: s, State: "done"}
		want[i] = s.ID
	}
	got, ok := quietIDsFast(list)
	if !ok {
		t.Fatal("expected quietIDsFast to handle embedded struct slice")
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if gotAll := quietIDs(list); !slices.Equal(gotAll, want) {
		t.Fatalf("quietIDs got %v want %v", gotAll, want)
	}
}

func BenchmarkVisibleCleanCJK(b *testing.B) {
	s := strings.Repeat("修复登录模块的问题并补充完整的集成测试用例，验证并发场景下的缓存一致性。\n", 8)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := Visible(s); len(out) != len(s) {
			b.Fatalf("unexpected len: %d", len(out))
		}
	}
}

func BenchmarkVisibleControl(b *testing.B) {
	s := strings.Repeat("cmd \x1b]0;title\x07 --flag\tval\r\n", 12)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := Visible(s); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkQuietIDsEmbeddedStructSlice(b *testing.B) {
	type embeddedListed struct {
		protocol.SessionSnapshot
		State string `json:"state"`
	}
	sessions := makeBenchmarkSessions(200)
	list := make([]embeddedListed, len(sessions))
	for i, s := range sessions {
		list[i] = embeddedListed{SessionSnapshot: s, State: "done"}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ids := quietIDs(list)
		if len(ids) != 200 {
			b.Fatalf("got %d ids", len(ids))
		}
	}
}

func BenchmarkMatchSession(b *testing.B) {
	sessions := makeBenchmarkSessions(200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a, err := matchSession(sessions, "000199")
		if err != nil || a.ID != "se-000199" {
			b.Fatalf("unexpected: %+v %v", a.ID, err)
		}
	}
}
