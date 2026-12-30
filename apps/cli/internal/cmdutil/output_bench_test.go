//go:build !js

package cmdutil

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass19FastWideExhaustive(t *testing.T) {
	ranges := [][2]rune{
		{0x3400, 0x9FFF},
		{0x3041, 0x3096},
		{0x30A1, 0x30FA},
		{0xAC00, 0xD7A3},
		{0xFF01, 0xFF60},
	}
	for _, rg := range ranges {
		for r := rg[0]; r <= rg[1]; r++ {
			if got := terminalColumns.RuneWidth(r); got != 2 {
				t.Fatalf("U+%04X RuneWidth = %d, want 2", r, got)
			}
		}
	}

	samples := []string{
		"",
		"plain ASCII 123",
		"修复登录模块 #42",
		"日本語テスト・カタカナ・한국어・ＡＢＣ",
		"combining e\u0301 and 漢\u0301",
		"emoji 🚀 and 👨‍👩‍👧‍👦",
		"ambiguous — … · °",
		"ctrl\x01ok\x7fdel",
		"修复\x01ok\x7fdel",
		"tab\there",
		"newline\nhere",
	}
	for _, s := range samples {
		if got, want := Columns(s), terminalColumns.StringWidth(s); got != want {
			t.Errorf("Columns(%q) = %d, want %d", s, got, want)
		}
		gw, gASCII, gok, _ := cellScan(s, false)
		if gok {
			want := terminalColumns.StringWidth(s)
			if gASCII {
				want = len(s)
			}
			if gw != want {
				t.Errorf("cellScan(%q) width = %d, want %d", s, gw, want)
			}
		}
	}
}

func TestPass19PlainTextAndColorsOnlyCJKANSIParity(t *testing.T) {
	refStrip := func(s string, keepSGR bool) string {
		var b strings.Builder
		var state byte
		for s != "" {
			seq, width, n, next := ansi.DecodeSequence(s, state, nil)
			if n <= 0 {
				break
			}
			if n > 2 && s[0] == '\x1b' && s[n-1] == 0x9c && s[n-2] != 0xc2 {
				n = stringEnd(s, n)
				seq = s[:n]
			}
			state, s = next, s[n:]
			switch {
			case width > 0, seq == "\n", seq == "\t":
				b.WriteString(seq)
			case keepSGR && len(seq) >= 3 && seq[0] == '\x1b' && seq[1] == '[' && seq[len(seq)-1] == 'm' && isSGRParams(seq[2:len(seq)-1]):
				b.WriteString(seq)
			case !hasDrives(seq):
				b.WriteString(seq)
			}
		}
		return b.String()
	}

	cases := []string{
		"\x1b[32m修复登录模块\x1b[0m pkg/auth · 日本語テスト 🚀\n",
		"\x1b[1;33m警告\x1b[0m: café naïve \u00a0 nbsp \u009b2J 終わり\x1b]0;✳ 本\x07done",
		"prefix \x1b[31m한국어\x1b[0m \xc2\x80\xc2\x9f\xc2\xa0\xc3\xa9 \x9b31mraw\x00end",
		"本\x1b]0;x\u009c本\x1b]8;;https://example.com\x07链接\x1b]8;;\x07本",
		"broken\xed\xa0\x80surrogate\xe0\x80\x80overlong\x1b[31mred\x1b[0m",
	}
	for i, tc := range cases {
		if got, want := PlainText(tc), refStrip(tc, false); got != want {
			t.Errorf("case %d PlainText(%q): got %q want %q", i, tc, got, want)
		}
		if got, want := colorsOnly(tc), refStrip(tc, true); got != want {
			t.Errorf("case %d colorsOnly(%q): got %q want %q", i, tc, got, want)
		}
	}
}

func TestPass19DeepestWorkspaceForParity(t *testing.T) {
	refDeepest := func(list []protocol.Workspace, dir string) (protocol.Workspace, bool) {
		var best protocol.Workspace
		found := false
		for _, w := range list {
			if w.Cwd == "" {
				continue
			}
			rel, err := filepath.Rel(w.Cwd, dir)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			if !found || len(w.Cwd) > len(best.Cwd) {
				best, found = w, true
			}
		}
		return best, found
	}

	list := []protocol.Workspace{
		{ID: "root", Cwd: "/"},
		{ID: "repo", Cwd: "/src/app"},
		{ID: "wt", Cwd: "/src/app/.worktrees/feat"},
		{ID: "sibling", Cwd: "/src/application"},
		{ID: "trailing", Cwd: "/src/app/sub/"},
		{ID: "dirty", Cwd: "/src/app/a/../b"},
		{ID: "empty", Cwd: ""},
	}
	dirs := []string{
		"/src/app",
		"/src/app/pkg/foo",
		"/src/app/.worktrees/feat",
		"/src/app/.worktrees/feat/internal/x",
		"/src/application/cmd",
		"/src/app/sub/file",
		"/src/app/b/child",
		"/elsewhere",
	}
	for _, dir := range dirs {
		got, gok := deepestWorkspaceFor(list, dir)
		want, wok := refDeepest(list, dir)
		if gok != wok || got.ID != want.ID {
			t.Errorf("deepestWorkspaceFor(%q) = (%q,%v), want (%q,%v)", dir, got.ID, gok, want.ID, wok)
		}
	}
}

func BenchmarkPlainTextCJKANSI(b *testing.B) {
	s := strings.Repeat("\x1b[32mPASS\x1b[0m 修复登录模块与缓存一致性测试 · 日本語テスト \x1b[2m(0.14s)\x1b[0m\n", 12)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := PlainText(s); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkColorsOnlyCJKANSI(b *testing.B) {
	s := strings.Repeat("\x1b[1;32m通过\x1b[0m 修复登录模块与缓存一致性 \x1b]0;构建进度\x07完成\x1b[2K\n", 10)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := colorsOnly(s); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkColumnsCJK(b *testing.B) {
	s := "修复登录模块问题 #123 并补充完整集成测试用例"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if w := Columns(s); w == 0 {
			b.Fatal("zero")
		}
	}
}

func BenchmarkDeepestWorkspaceFor(b *testing.B) {
	list := make([]protocol.Workspace, 60)
	for i := range list {
		list[i] = protocol.Workspace{
			ID:  fmt.Sprintf("ws-%03d", i),
			Cwd: fmt.Sprintf("/Users/developer/workspace/project-%02d/.worktrees/branch-%02d", i%10, i),
		}
	}
	dir := "/Users/developer/workspace/project-07/.worktrees/branch-47/apps/cli/internal/cmdutil"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ws, ok := deepestWorkspaceFor(list, dir)
		if !ok || ws.ID != "ws-047" {
			b.Fatalf("got %q %v", ws.ID, ok)
		}
	}
}
