package office

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kardianos/xls"
	"github.com/kardianos/xls/yymmdd"
	"github.com/xuri/excelize/v2"
)

const (
	// days1904 is how many days the date system of old Mac workbooks starts after the usual one.
	days1904 = 1462
	// Widths of a column in characters: what fits its text, within these limits. The reader does not tell the widths of the file.
	minColumn, maxColumn = 9, 60
)

// WorkbookFromXLS turns a workbook in the binary format Excel used before 2007 (.xls) into an .xlsx one, for a viewer that knows only that: the values with their number and date formats, merged cells and the names of the sheets. Fonts, colors, charts and pictures are left out, and formulas give the results that the file holds. A file that is an .xlsx one under the old name comes back as it is.
func WorkbookFromXLS(data []byte) ([]byte, error) {
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return data, nil
	}
	old, err := xls.OpenReader(bytes.NewReader(data), "")
	switch {
	case errors.Is(err, xls.ErrEncrypted), errors.Is(err, xls.ErrUnsupportedVersion):
		return nil, fmt.Errorf("%w: %v", ErrProtected, err)
	case err != nil:
		return nil, fmt.Errorf("%w: %v", ErrNotDocument, err)
	}
	book := excelize.NewFile()
	defer book.Close()
	// Move the starter sheet out of the way so a sheet named Sheet1 (in any case) keeps its exact name and order.
	placeholder := unusedSheetName(old)
	if err := book.SetSheetName(book.GetSheetName(0), placeholder); err != nil {
		return nil, err
	}
	styles := map[string]int{"": 0, "General": 0}
	shown := false
	for i := range old.NumSheets() {
		sheet, err := old.GetSheet(i)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotDocument, err)
		}
		if sheet.Type != xls.SheetWorksheet {
			continue
		}
		at, err := book.NewSheet(sheet.Name)
		if err != nil {
			return nil, err
		}
		if err := copySheet(book, sheet, styles); err != nil {
			return nil, err
		}
		switch {
		case sheet.Visibility != xls.WorkSheetVisible:
			err = book.SetSheetVisible(sheet.Name, false)
		case !shown:
			shown = true
			book.SetActiveSheet(at)
		}
		if err != nil {
			return nil, err
		}
	}
	if !shown {
		return nil, fmt.Errorf("%w: no worksheet", ErrNotDocument)
	}
	if err := book.DeleteSheet(placeholder); err != nil {
		return nil, err
	}
	out, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// unusedSheetName returns a valid Excel sheet name that does not match any worksheet in book (case-insensitively).
func unusedSheetName(book *xls.WorkBook) string {
	for i := 0; ; i++ {
		name := "__kaji_tmp_" + strconv.Itoa(i)
		if !hasSheetFold(book, name) {
			return name
		}
	}
}

func hasSheetFold(book *xls.WorkBook, name string) bool {
	for i := range book.NumSheets() {
		if s, err := book.GetSheet(i); err == nil && s.Type == xls.SheetWorksheet && strings.EqualFold(s.Name, name) {
			return true
		}
	}
	return false
}

// copySheet writes the cells of sheet into the sheet of the same name in book. styles are the number formats that book has already, by their code.
func copySheet(book *excelize.File, sheet *xls.WorkSheet, styles map[string]int) error {
	out, err := book.NewStreamWriter(sheet.Name)
	if err != nil {
		return err
	}
	widths := map[int]int{}
	for _, row := range sheet.Rows() {
		for _, col := range row.Cols() {
			widths[col] = max(widths[col], utf8.RuneCountInString(row.ColExact(col))+2)
		}
	}
	for col := range 256 {
		if w, ok := widths[col]; ok {
			if err := out.SetColWidth(col+1, col+1, float64(min(max(w, minColumn), maxColumn))); err != nil {
				return err
			}
		}
	}
	for _, row := range sheet.Rows() {
		cols := row.Cols()
		if len(cols) == 0 {
			continue
		}
		cells := make([]any, cols[len(cols)-1]+1)
		for _, col := range cols {
			// A cell that a merged one covers shows the other's value.
			if row.ColExact(col) == "" {
				continue
			}
			if cells[col], err = copyCell(book, row.Value(col), styles); err != nil {
				return err
			}
		}
		at, err := excelize.CoordinatesToCellName(1, row.Index()+1)
		if err != nil {
			return err
		}
		if err := out.SetRow(at, cells); err != nil {
			return err
		}
	}
	for _, m := range sheet.MergedCells() {
		from, err := excelize.CoordinatesToCellName(m.FirstCol+1, m.FirstRow+1)
		if err != nil {
			return err
		}
		to, err := excelize.CoordinatesToCellName(m.LastCol+1, m.LastRow+1)
		if err != nil {
			return err
		}
		if err := out.MergeCell(from, to); err != nil {
			return err
		}
	}
	return out.Flush()
}

func copyCell(book *excelize.File, v xls.CellValue, styles map[string]int) (any, error) {
	switch v.Kind {
	case xls.KindString, xls.KindError:
		return v.Text, nil
	case xls.KindBool:
		return v.Bool, nil
	case xls.KindNumber, xls.KindDate:
	default:
		return nil, nil
	}
	n := v.Float
	if v.Kind == xls.KindDate {
		if t, ok := yymmdd.SerialTime(n, false); !ok || !t.Equal(v.Time) {
			n += days1904
		}
	}
	id, ok := styles[v.Format]
	if !ok {
		var err error
		if id, err = book.NewStyle(&excelize.Style{CustomNumFmt: &v.Format}); err != nil {
			// An odd format costs the cell its look, not its value.
			id = 0
		}
		styles[v.Format] = id
	}
	return excelize.Cell{StyleID: id, Value: n}, nil
}
