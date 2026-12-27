//go:build !js

package providers

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func changedPartBaseline(file, before, after string) editPart {
	a, b := splitLines(before), splitLines(after)
	start := 0
	for start < min(len(a), len(b)) && a[start] == b[start] {
		start++
	}
	end := 0
	for end < min(len(a), len(b))-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	start, end = max(0, start-editContext), max(0, end-editContext)
	return editPart{file: file, before: a[start : len(a)-end], after: b[start : len(b)-end]}
}

func hunksPartBaseline(file, diff string) editPart {
	p := editPart{file: file}
	var oldLeft, newLeft int
	first := true
	for _, line := range splitLines(diff) {
		if oldLeft <= 0 && newLeft <= 0 {
			fields := strings.Fields(line)
			if len(fields) >= 4 && fields[0] == "@@" && strings.HasPrefix(fields[1], "-") && strings.HasPrefix(fields[2], "+") {
				parseCount := func(r string) (int, bool) {
					_, n, ok := strings.Cut(r[1:], ",")
					if !ok {
						return 1, true
					}
					v, err := strconv.Atoi(n)
					return v, err == nil
				}
				o, ok1 := parseCount(fields[1])
				n, ok2 := parseCount(fields[2])
				if ok1 && ok2 {
					oldLeft, newLeft = o, n
					if !first {
						p.before, p.after = append(p.before, editGap), append(p.after, editGap)
					}
					first = false
				}
			}
			continue
		}
		mark, text := byte(' '), ""
		if line != "" {
			mark, text = line[0], line[1:]
		}
		switch mark {
		case '-':
			p.before = append(p.before, text)
			oldLeft--
		case '+':
			p.after = append(p.after, text)
			newLeft--
		case ' ':
			p.before, p.after = append(p.before, text), append(p.after, text)
			oldLeft--
			newLeft--
		}
	}
	return p
}

func TestPass8EditPartsParity(t *testing.T) {
	lines50 := make([]string, 50)
	for i := range lines50 {
		lines50[i] = fmt.Sprintf("line %03d: payload content here", i)
	}
	base50 := strings.Join(lines50, "\n") + "\n"
	editMid := slices.Clone(lines50)
	editMid[25] = "line 025: UPDATED"
	insertMid := slices.Insert(slices.Clone(lines50), 25, "inserted A", "inserted B")
	deleteMid := slices.Delete(slices.Clone(lines50), 24, 27)
	appendEnd := append(slices.Clone(lines50), "new tail 1", "new tail 2")
	prependStart := append([]string{"new head"}, lines50...)

	cases := []struct {
		name          string
		before, after string
	}{
		{"empty_both", "", ""},
		{"empty_before", "", "a\nb\n"},
		{"empty_after", "a\nb\n", ""},
		{"single_newline_before", "\n", "a\n"},
		{"single_newline_after", "a\n", "\n"},
		{"two_empty_lines", "\n\n", "x\n\n"},
		{"many_empty_lines", "a\n\n\n\n\n\n", "b\n\n\n\n\n\n"},
		{"identical_short", "a\nb\n", "a\nb\n"},
		{"identical_no_nl", "a\nb", "a\nb\n"},
		{"identical_long", base50, base50},
		{"edit_mid", base50, strings.Join(editMid, "\n") + "\n"},
		{"insert_mid", base50, strings.Join(insertMid, "\n") + "\n"},
		{"delete_mid", base50, strings.Join(deleteMid, "\n") + "\n"},
		{"append_end", base50, strings.Join(appendEnd, "\n") + "\n"},
		{"truncate_end", strings.Join(appendEnd, "\n") + "\n", base50},
		{"prepend_start", base50, strings.Join(prependStart, "\n") + "\n"},
		{"drop_start", strings.Join(prependStart, "\n") + "\n", base50},
		{"overlapping_dup_lines", "a\na\na\na\na\n", "a\na\na\n"},
		{"single_line_change", "foo", "bar"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := changedPart("f.go", tc.before, tc.after)
			want := changedPartBaseline("f.go", tc.before, tc.after)
			if !slices.Equal(got.before, want.before) || !slices.Equal(got.after, want.after) {
				t.Fatalf("changedPart(%s):\n got before=%q after=%q\nwant before=%q after=%q", tc.name, got.before, got.after, want.before, want.after)
			}
		})
	}

	diff := "diff --git a/f.go b/f.go\n--- a/f.go\n+++ b/f.go\n@@ -1,4 +1,5 @@ func main() {\n a\n-b\n+B1\n+B2\n c\n d\n@@ -40 +41,2 @@\n-old\n+new\n+newer\n"
	gotH := hunksPart("f.go", diff)
	wantH := hunksPartBaseline("f.go", diff)
	if !slices.Equal(gotH.before, wantH.before) || !slices.Equal(gotH.after, wantH.after) {
		t.Fatalf("hunksPart mismatch:\n got=%+v\nwant=%+v", gotH, wantH)
	}
}

func BenchmarkChangedPart_2000Lines_Pass8(b *testing.B) {
	lines := make([]string, 2000)
	for i := range lines {
		lines[i] = fmt.Sprintf("func handler_%04d(ctx context.Context) error { return nil }", i)
	}
	before := strings.Join(lines, "\n") + "\n"
	lines[1000] = "func handler_1000(ctx context.Context) error { return fmt.Errorf(\"updated\") }"
	after := strings.Join(lines, "\n") + "\n"

	b.Run("Optimized", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			p := changedPart("server.go", before, after)
			if len(p.before) == 0 {
				b.Fatal("empty")
			}
		}
	})
	b.Run("Baseline", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			p := changedPartBaseline("server.go", before, after)
			if len(p.before) == 0 {
				b.Fatal("empty")
			}
		}
	})
}

func BenchmarkHunksPart_Pass8(b *testing.B) {
	var sb strings.Builder
	for h := 0; h < 20; h++ {
		fmt.Fprintf(&sb, "@@ -%d,6 +%d,6 @@ func f%d() {\n", h*50+1, h*50+1, h)
		sb.WriteString(" ctx1\n ctx2\n-old1\n-old2\n+new1\n+new2\n ctx3\n ctx4\n")
	}
	diff := sb.String()

	b.Run("Optimized", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			p := hunksPart("server.go", diff)
			if len(p.before) == 0 {
				b.Fatal("empty")
			}
		}
	})
	b.Run("Baseline", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			p := hunksPartBaseline("server.go", diff)
			if len(p.before) == 0 {
				b.Fatal("empty")
			}
		}
	})
}
