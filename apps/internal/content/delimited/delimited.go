// Package delimited reads CSV and TSV text as the table it holds.
package delimited

import (
	"bufio"
	"encoding/csv"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

var bufioPool = sync.Pool{
	New: func() any {
		return bufio.NewReaderSize(nil, 4096)
	},
}

// Table is the content of a CSV or TSV file. Its records can differ in length.
type Table struct {
	// Header is the first record.
	Header []string
	// Rows are the records after it.
	Rows [][]string
	// Columns is the number of fields of the longest record.
	Columns int

	text  string
	comma byte
	// starts holds where the reader stood in text before each record, the header first.
	starts []int
	// startLines holds the 1-indexed line number corresponding to each starts[i].
	startLines []int
	// totalLines is 1 + the number of '\n' bytes in text.
	totalLines int
}

// Cell returns the text at row and column, empty past the end of a short record.
func (t *Table) Cell(row, column int) string {
	if row < 0 || row >= len(t.Rows) || column < 0 || column >= len(t.Rows[row]) {
		return ""
	}
	return t.Rows[row][column]
}

// Parse reads text, whose fields are separated by tabs when tabs is set and by the separator that fits best otherwise. It takes what it can from a text that breaks the rules of the format.
func Parse(text string, tabs bool) *Table {
	clean := strings.TrimPrefix(text, "\ufeff")
	comma := byte('\t')
	if !tabs {
		comma = separator(clean)
	}
	t := &Table{
		text:  clean,
		comma: comma,
	}
	if len(clean) == 0 {
		t.totalLines = 1
		return t
	}

	nlCount := strings.Count(clean, "\n")
	t.totalLines = nlCount + 1
	estRows := max(nlCount, 1)

	t.starts = make([]int, 0, estRows+1)
	t.startLines = make([]int, 0, estRows+1)

	br := bufioPool.Get().(*bufio.Reader)
	defer func() {
		br.Reset(nil)
		bufioPool.Put(br)
	}()
	var sr strings.Reader
	sr.Reset(clean)
	br.Reset(&sr)
	r := csv.NewReader(br)
	r.Comma, r.FieldsPerRecord, r.LazyQuotes, r.ReuseRecord = rune(comma), -1, true, true

	// left is how many cells can still come: no more than the separators and line ends allow. A line with many cells beside short ones would otherwise reserve gigabytes for a small file.
	left := strings.Count(clean, string(rune(comma))) + t.totalLines
	var (
		cells   []string
		lastOff = 0
		lineNum = 1
	)

	for {
		start := int(r.InputOffset())
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue
		}
		if start > lastOff {
			lineNum += strings.Count(clean[lastOff:start], "\n")
			lastOff = start
		}
		n := len(record)
		var row []string
		if cells == nil {
			// As many cells as a table of equal records has.
			cells = make([]string, n, max(min((estRows+1)*n, left), n))
			copy(cells, record)
			row = cells[:n:n]
			t.Rows = make([][]string, 0, estRows)
		} else if cap(cells)-len(cells) >= n {
			off := len(cells)
			cells = append(cells, record...)
			row = cells[off:len(cells):len(cells)]
		} else {
			cells = make([]string, n, max(min(max(len(cells)/2, n*64, 256), left), n))
			copy(cells, record)
			row = cells[:n:n]
		}
		left -= n

		t.starts = append(t.starts, start)
		t.startLines = append(t.startLines, lineNum)
		if n > t.Columns {
			t.Columns = n
		}
		if t.Header == nil {
			t.Header = row
		} else {
			t.Rows = append(t.Rows, row)
		}
	}

	if len(t.starts) == 0 {
		t.starts = nil
		t.startLines = nil
	}
	return t
}

// Find returns the cell that holds a place in the text Parse got: line from 1 and column in bytes from 0. A row of -1 is the header.
func (t *Table) Find(line, column int) (row, col int, ok bool) {
	if len(t.starts) == 0 || line < 1 || line > t.totalLines {
		return 0, 0, false
	}
	// Locate the record starting at or before line in O(log N), then advance within that record to the start of line.
	record := max(sort.SearchInts(t.startLines, line+1)-1, 0)
	at := t.starts[record]
	for range line - t.startLines[record] {
		n := strings.IndexByte(t.text[at:], '\n')
		if n < 0 {
			return 0, 0, false
		}
		at += n + 1
	}
	at = min(at+column, len(t.text))
	if record+1 < len(t.starts) && at >= t.starts[record+1] {
		record = max(sort.SearchInts(t.starts, at+1)-1, 0)
	}
	start := t.starts[record]
	recText := t.text[start:]
	if record+1 < len(t.starts) && t.starts[record+1] > start {
		recText = t.text[start:t.starts[record+1]]
	}
	br := bufioPool.Get().(*bufio.Reader)
	defer func() {
		br.Reset(nil)
		bufioPool.Put(br)
	}()
	var sr strings.Reader
	sr.Reset(recText)
	br.Reset(&sr)
	r := csv.NewReader(br)
	r.Comma, r.FieldsPerRecord, r.LazyQuotes, r.ReuseRecord = rune(t.comma), -1, true, true
	fields, err := r.Read()
	if err != nil {
		return 0, 0, false
	}
	relLine := line - (t.startLines[record] - 1)
	for i := range fields {
		if l, c := r.FieldPos(i); l > relLine || l == relLine && c > column+1 {
			break
		}
		col = i
	}
	return record - 1, col, true
}

func reader(text string, comma rune) *csv.Reader {
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
	return r
}

const (
	sampleBytes   = 64 << 10
	sampleRecords = 20
)

var candidateSeparators = [4]byte{',', ';', '\t', '|'}

// separator is the one of , ; tab and | that splits the most of the first records into the same number of fields. Where the comma is the decimal mark, programs separate fields with semicolons, so the name of the format says little.
func separator(text string) byte {
	sample := text[:min(len(text), sampleBytes)]
	best, most := byte(','), 0
	br := bufioPool.Get().(*bufio.Reader)
	defer func() {
		br.Reset(nil)
		bufioPool.Put(br)
	}()
	var sr strings.Reader
	for _, comma := range candidateSeparators {
		if strings.IndexByte(sample, comma) < 0 {
			continue
		}
		sr.Reset(sample)
		br.Reset(&sr)
		r := csv.NewReader(br)
		r.Comma, r.FieldsPerRecord, r.LazyQuotes, r.ReuseRecord = rune(comma), -1, true, true
		var counts [64]int
		var overflow map[int]int
		same := 0
		for range sampleRecords {
			record, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			if n := len(record); n > 1 {
				var c int
				if n < len(counts) {
					counts[n]++
					c = counts[n]
				} else {
					if overflow == nil {
						overflow = make(map[int]int)
					}
					overflow[n]++
					c = overflow[n]
				}
				if c > same {
					same = c
				}
			}
		}
		if same > most {
			best, most = comma, same
			if most == sampleRecords {
				break
			}
		}
	}
	return best
}
