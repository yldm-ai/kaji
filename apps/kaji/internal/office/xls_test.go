package office

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestWorkbookFromXLS(t *testing.T) {
	read := func(name string) *excelize.File {
		t.Helper()
		old, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		data, err := WorkbookFromXLS(old)
		if err != nil {
			t.Fatal(err)
		}
		book, err := excelize.OpenReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = book.Close() })
		if again, err := WorkbookFromXLS(data); err != nil || !bytes.Equal(again, data) {
			t.Errorf("an .xlsx file under the old name did not come back as it is: %v", err)
		}
		return book
	}
	book := read("budget.xls")
	if got := book.GetSheetList(); len(got) != 3 || got[0] != "Budget 2003" || got[1] != "Notes" {
		t.Fatalf("sheets = %q", got)
	}
	if visible, err := book.GetSheetVisible("Old"); err != nil || visible {
		t.Errorf("the hidden sheet shows: %v", err)
	}
	for cell, want := range map[string]string{"A1": "Storefront budget", "A3": "Shop fittings and lighting", "A4": "Café tables", "B3": "2003-03-01", "C4": "4,300.50", "D4": "17.2%", "D6": "TRUE"} {
		if got, err := book.GetCellValue("Budget 2003", cell); err != nil || got != want {
			t.Errorf("%s = %q, want %q (%v)", cell, got, want, err)
		}
	}
	if got, err := book.GetCellValue("Notes", "A2"); err != nil || got != "13:30" {
		t.Errorf("the time is %q (%v)", got, err)
	}
	if merged, err := book.GetMergeCells("Budget 2003"); err != nil || len(merged) != 1 || merged[0].GetStartAxis() != "A1" || merged[0].GetEndAxis() != "D1" {
		t.Errorf("merged cells = %v (%v)", merged, err)
	}
	// Excel for Mac counted the days from 1904.
	if got, err := read("mac1904.xls").GetCellValue("Sheet1", "A1"); err != nil || got != "2003-03-01" {
		t.Errorf("a date counted from 1904 is %q (%v)", got, err)
	}

	for _, damaged := range [][]byte{nil, []byte("Item,Cost\n"), []byte("\xd0\xcf\x11\xe0 and nothing else")} {
		if _, err := WorkbookFromXLS(damaged); !errors.Is(err, ErrNotDocument) {
			t.Errorf("%q gives %v", damaged, err)
		}
	}
}

func TestWorkbookFromXLSSheet1NamingAndOrder(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "budget.xls"))
	if err != nil {
		t.Fatal(err)
	}
	type sheetSpec struct {
		name  string
		grbit uint16
	}
	// patchBudgetSheets rewrites the three contiguous BOUNDSHEET records of budget.xls
	// ("Budget 2003" [11], "Notes" [5], "Old" [3], total 19 bytes of ASCII names) while
	// keeping the workbook stream size and every sheet offset identical.
	patchBudgetSheets := func(t *testing.T, specs [3]sheetSpec) []byte {
		t.Helper()
		type rec struct {
			off    int
			reclen int
		}
		var recs []rec
		for i := 0; i < len(base)-4; i++ {
			if base[i] != 0x85 || base[i+1] != 0x00 {
				continue
			}
			n := int(binary.LittleEndian.Uint16(base[i+2 : i+4]))
			if i+4+n > len(base) || n < 8 {
				continue
			}
			body := base[i+4 : i+4+n]
			cch := int(body[6])
			if 8+cch != n {
				continue
			}
			switch string(body[8:]) {
			case "Budget 2003", "Notes", "Old":
				recs = append(recs, rec{off: i, reclen: n})
			}
		}
		if len(recs) != 3 {
			t.Fatalf("found %d BOUNDSHEET records, want 3", len(recs))
		}
		start := recs[0].off
		end := recs[2].off + 4 + recs[2].reclen
		var chunk []byte
		for i, r := range recs {
			body := slices.Clone(base[r.off+4 : r.off+4+r.reclen])
			binary.LittleEndian.PutUint16(body[4:6], specs[i].grbit)
			body[6] = byte(len(specs[i].name))
			body = append(body[:8], specs[i].name...)
			var hdr [4]byte
			binary.LittleEndian.PutUint16(hdr[0:2], 0x0085)
			binary.LittleEndian.PutUint16(hdr[2:4], uint16(len(body)))
			chunk = append(chunk, hdr[:]...)
			chunk = append(chunk, body...)
		}
		if len(chunk) != end-start {
			t.Fatalf("patched BOUNDSHEET bytes = %d, want %d", len(chunk), end-start)
		}
		out := make([]byte, 0, len(base))
		out = append(out, base[:start]...)
		out = append(out, chunk...)
		out = append(out, base[end:]...)
		return out
	}

	cases := []struct {
		name       string
		specs      [3]sheetSpec
		wantSheets []string
		wantActive string
		wantCell   string
		wantVal    string
	}{
		{
			name:       "lowercase sheet1 is preserved and not deleted",
			specs:      [3]sheetSpec{{"sheet1", 0}, {"Notes12345", 0}, {"Old", 1}},
			wantSheets: []string{"sheet1", "Notes12345", "Old"},
			wantActive: "sheet1",
			wantCell:   "A1",
			wantVal:    "Storefront budget",
		},
		{
			name:       "Sheet1 in second position keeps original order",
			specs:      [3]sheetSpec{{"Budget1234", 0}, {"Sheet1", 0}, {"Old", 1}},
			wantSheets: []string{"Budget1234", "Sheet1", "Old"},
			wantActive: "Budget1234",
			wantCell:   "A1",
			wantVal:    "Storefront budget",
		},
		{
			name:       "hidden Sheet1 first leaves second visible sheet active",
			specs:      [3]sheetSpec{{"Sheet1", 1}, {"Budget2003", 0}, {"Old", 1}},
			wantSheets: []string{"Sheet1", "Budget2003", "Old"},
			wantActive: "Budget2003",
			wantCell:   "A2",
			wantVal:    "13:30",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := WorkbookFromXLS(patchBudgetSheets(t, tc.specs))
			if err != nil {
				t.Fatalf("WorkbookFromXLS: %v", err)
			}
			book, err := excelize.OpenReader(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("OpenReader: %v", err)
			}
			defer book.Close()
			if got := book.GetSheetList(); !slices.Equal(got, tc.wantSheets) {
				t.Fatalf("sheets = %q, want %q", got, tc.wantSheets)
			}
			if got := book.GetSheetName(book.GetActiveSheetIndex()); got != tc.wantActive {
				t.Errorf("active sheet = %q, want %q", got, tc.wantActive)
			}
			if got, err := book.GetCellValue(tc.wantActive, tc.wantCell); err != nil || got != tc.wantVal {
				t.Errorf("%s!%s = %q (%v), want %q", tc.wantActive, tc.wantCell, got, err, tc.wantVal)
			}
		})
	}
}
