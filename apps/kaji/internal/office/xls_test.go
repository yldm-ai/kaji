package office

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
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
