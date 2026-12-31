package delimited

import (
	"encoding/csv"
	"errors"
	"io"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for name, c := range map[string]struct {
		text    string
		tabs    bool
		header  []string
		rows    [][]string
		columns int
	}{
		"commas":                     {"name,price\nTea,3\n", false, []string{"name", "price"}, [][]string{{"Tea", "3"}}, 2},
		"decimal commas":             {"name;price\nTea;3,50\nJam;4,25\n", false, []string{"name", "price"}, [][]string{{"Tea", "3,50"}, {"Jam", "4,25"}}, 2},
		"commas in the text":         {"id;note\n1;red, green, blue\n2;none\n", false, []string{"id", "note"}, [][]string{{"1", "red, green, blue"}, {"2", "none"}}, 2},
		"tabs in a CSV":              {"a\tb\n1\t2\n", false, []string{"a", "b"}, [][]string{{"1", "2"}}, 2},
		"commas in a TSV":            {"a,b\tc\n1,2\t3\n", true, []string{"a,b", "c"}, [][]string{{"1,2", "3"}}, 2},
		"byte order mark, CRLF":      {"\ufeffa,b\r\n1,2\r\n", false, []string{"a", "b"}, [][]string{{"1", "2"}}, 2},
		"quotes and a line break":    {"a,b\n\"say \"\"hi\"\"\",\"two\nlines\"\n", false, []string{"a", "b"}, [][]string{{`say "hi"`, "two\nlines"}}, 2},
		"records of unequal lengths": {"a,b\n1\n1,2,3\n", false, []string{"a", "b"}, [][]string{{"1"}, {"1", "2", "3"}}, 3},
		"stray quote":                {"a,b\n5\" pipe,2\n", false, []string{"a", "b"}, [][]string{{`5" pipe`, "2"}}, 2},
		"one column":                 {"a\n1\n", false, []string{"a"}, [][]string{{"1"}}, 1},
		"nothing":                    {"\n", false, nil, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			got := Parse(c.text, c.tabs)
			if !reflect.DeepEqual(got.Header, c.header) || !reflect.DeepEqual(got.Rows, c.rows) || got.Columns != c.columns {
				t.Errorf("got %q, %q, %d columns", got.Header, got.Rows, got.Columns)
			}
		})
	}
	if short := Parse("a,b\n1\n", false); short.Cell(0, 1) != "" || short.Cell(3, 0) != "" {
		t.Error("a cell that is not in the text has text")
	}
}

func TestFind(t *testing.T) {
	const text = "\ufeffname,note,price\nTea,\"green\nand black\",3\n\nJam,plum,4\n"
	table := Parse(text, false)
	for word, want := range map[string][2]int{
		"note": {-1, 1}, "Tea": {0, 0}, "green": {0, 1}, "black": {0, 1}, "3": {0, 2}, "Jam": {1, 0}, "plum": {1, 1}, "4": {1, 2},
	} {
		at := strings.Index(text, word)
		line := strings.LastIndexByte(text[:at], '\n') + 1
		column := at - line
		if line == 0 {
			column -= len("\ufeff")
		}
		row, col, ok := table.Find(strings.Count(text[:at], "\n")+1, column)
		if !ok || [2]int{row, col} != want {
			t.Errorf("%q is in row %d, column %d (%v), want %v", word, row, col, ok, want)
		}
	}
	if _, _, ok := table.Find(90, 0); ok {
		t.Error("found a line that is not there")
	}
	if _, _, ok := Parse("", false).Find(1, 0); ok {
		t.Error("found a cell in an empty text")
	}
}

// TestMatchesEncodingCSV verifies exact parity with encoding/csv (LazyQuotes=true, FieldsPerRecord=-1) across edge cases.
func TestMatchesEncodingCSV(t *testing.T) {
	refParse := func(text string, comma rune) (header []string, rows [][]string, cols int, starts []int) {
		clean := strings.TrimPrefix(text, "\ufeff")
		r := csv.NewReader(strings.NewReader(clean))
		r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
		for {
			start := int(r.InputOffset())
			rec, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				continue
			}
			starts = append(starts, start)
			cols = max(cols, len(rec))
			if header == nil {
				header = rec
			} else {
				rows = append(rows, rec)
			}
		}
		return
	}
	refFind := func(text string, comma rune, starts []int, line, column int) (int, int, bool) {
		clean := strings.TrimPrefix(text, "\ufeff")
		if len(starts) == 0 || line < 1 {
			return 0, 0, false
		}
		at := 0
		for range line - 1 {
			n := strings.IndexByte(clean[at:], '\n')
			if n < 0 {
				return 0, 0, false
			}
			at += n + 1
		}
		at = min(at+column, len(clean))
		record := max(sort.SearchInts(starts, at+1)-1, 0)
		start := starts[record]
		r := csv.NewReader(strings.NewReader(clean[start:]))
		r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
		fields, err := r.Read()
		if err != nil {
			return 0, 0, false
		}
		line -= strings.Count(clean[:start], "\n")
		col := 0
		for i := range fields {
			if l, c := r.FieldPos(i); l > line || l == line && c > column+1 {
				break
			}
			col = i
		}
		return record - 1, col, true
	}

	cases := []struct {
		name string
		text string
		tabs bool
	}{
		{"empty", "", false},
		{"only_newlines", "\n\r\n\n", false},
		{"trailing_cr_eof", "a,b\r\n1,2\r", false},
		{"bare_cr_only", "\r", false},
		{"trailing_comma", "a,b,\n1,2,\n", false},
		{"trailing_comma_no_nl", "a,b,\n1,2,", false},
		{"multiline_crlf_quoted", "a,b,c\r\n1,\"hello\r\nworld\r\n\r\n!\",3\r\n\r\n4,\"escaped \"\"q\"\"\",6", false},
		{"lazy_quotes_in_quoted", "a,b\n\"foo\"bar\",baz\n\"unterminated\nline2", false},
		{"unterminated_at_eof", "a,b\n1,\"open", false},
		{"leading_blank_lines", "\n\r\n\ufeffa,b\n1,2\n", false},
		{"wide_70_cols", strings.Repeat("c,", 70) + "end\n" + strings.Repeat("1,", 70) + "2\n", false},
		{"pipe_delim", "a|b|c\n1|2|3\n4|5|6\n", false},
		{"semicolon_decimal", "name;price;note\nTea;3,50;\"a;b\"\nJam;4,25;ok\n", false},
		{"tsv_with_quotes", "a\tb\n\"x\"\"y\"\tz\n", true},
		{"unicode_fields", "名前,価格\nお茶,\"1,200円\n税込\"\n", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Parse(tc.text, tc.tabs)
			comma := rune(got.comma)
			wantH, wantR, wantC, wantStarts := refParse(tc.text, comma)
			if !reflect.DeepEqual(got.Header, wantH) {
				t.Fatalf("Header = %#v, want %#v", got.Header, wantH)
			}
			if !reflect.DeepEqual(got.Rows, wantR) {
				t.Fatalf("Rows = %#v, want %#v", got.Rows, wantR)
			}
			if got.Columns != wantC {
				t.Fatalf("Columns = %d, want %d", got.Columns, wantC)
			}
			if !reflect.DeepEqual(got.starts, wantStarts) {
				t.Fatalf("starts = %v, want %v", got.starts, wantStarts)
			}
			clean := strings.TrimPrefix(tc.text, "\ufeff")
			lines := strings.Count(clean, "\n") + 2
			for l := 1; l <= lines; l++ {
				for _, c := range []int{0, 1, 2, 5, 10, 30} {
					gr, gc, gok := got.Find(l, c)
					wr, wc, wok := refFind(tc.text, comma, wantStarts, l, c)
					if gr != wr || gc != wc || gok != wok {
						t.Fatalf("Find(%d, %d) = (%d, %d, %v), want (%d, %d, %v)", l, c, gr, gc, gok, wr, wc, wok)
					}
				}
			}
		})
	}
}

// A line with many cells in a small file must not reserve a cell of every column for every line, whether it is the header above short lines or stands below a short one.
func TestParseTakesMemoryForTheCellsThereAre(t *testing.T) {
	for name, c := range map[string]struct {
		text          string
		columns, rows int
	}{
		"a long header":                {strings.Repeat("h,", 1999) + "h\n" + strings.Repeat("1\n", 20000), 2000, 20000},
		"a long line below a title":    {"Report\n" + strings.Repeat(",", 100000) + "\n1,2\n", 100001, 2},
		"longer and longer lines":      {"a\n" + strings.Repeat(",", 100) + "\n" + strings.Repeat(",", 7000) + "\n" + strings.Repeat(",", 100000) + "\n1,2\n", 100001, 4},
		"a long line above many lines": {"Report\n" + strings.Repeat(",", 100000) + "\n" + strings.Repeat("1,2\n", 20000), 100001, 20001},
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			table := Parse(c.text, false)
			runtime.ReadMemStats(&after)
			if table.Columns != c.columns || len(table.Rows) != c.rows {
				t.Fatalf("%d columns, %d rows", table.Columns, len(table.Rows))
			}
			if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 64 {
				t.Errorf("a file of %d kB took %d MB", len(c.text)>>10, mb)
			}
		})
	}
}
