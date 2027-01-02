package office

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// rawValues reads numbers as they are saved, without their format.
var rawValues = excelize.Options{RawCellValue: true}

// Reading returns the document in data with edits as a file for a viewer that draws what files hold and calculates nothing. The formulas of a workbook whose results the file lacks, as after an edit or in files written by programs other than Excel, are replaced by their results, so the file is for viewing only and never for saving.
//
// Without edits, data that needs no change or that cannot be read comes back as it is: the viewer says what is wrong with it.
func Reading(ctx context.Context, name string, data []byte, edits Edits) (out []byte, err error) {
	workbook := KindOf(name) == KindWorkbook
	if !workbook && len(edits) == 0 {
		return data, nil
	}
	// As in Load, a damaged file must not take the app with it.
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("damaged document: %v", r)
		}
		if err != nil && len(edits) == 0 {
			out, err = data, nil
		}
	}()
	// What the document itself would show is not needed, so no results are calculated for it.
	none, cancel := context.WithCancel(ctx)
	cancel()
	doc, err := loadUntil(none, name, data, edits)
	if err != nil {
		return nil, err
	}
	if workbook {
		if _, err := doc.book.ensureExcelize(); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, calculationTime)
		defer cancel()
		filled, err := doc.book.fillResults(ctx)
		if err != nil {
			return nil, err
		}
		if !filled && len(edits) == 0 {
			return data, nil
		}
	}
	return doc.Bytes()
}

// fillResults puts the result of every formula that has none saved in the formula's place and reports whether there were any. One that cannot be calculated shows as its text, as in the editor's grid.
func (b *workbook) fillResults(ctx context.Context) (bool, error) {
	var cells []cellRef
	var texts []string
	// All are calculated before the first is written, as one needs the formulas of others.
	for _, sheet := range b.file.GetSheetList() {
		for cell, formula := range b.formulas(sheet) {
			if saved, err := b.file.GetCellValue(sheet, cell, rawValues); err != nil || saved != "" {
				continue
			}
			cells, texts = append(cells, cellRef{sheet, cell}), append(texts, "="+formula)
		}
	}
	b.calculate(ctx, cells, true, func(i int, text string) { texts[i] = text })
	for i, c := range cells {
		text := texts[i]
		var err error
		if n, parseErr := strconv.ParseFloat(text, 64); parseErr == nil && plainNumber(text, n) {
			err = b.file.SetCellFloat(c.Sheet, c.Cell, n, -1, 64)
		} else if text == "TRUE" || text == "FALSE" {
			err = b.file.SetCellBool(c.Sheet, c.Cell, text == "TRUE")
		} else {
			err = b.setText(c.Sheet, c.Cell, text)
		}
		if err != nil {
			return false, err
		}
	}
	return len(cells) > 0, nil
}

// plainNumber reports whether text is how n is written, which a text such as 007 is not.
func plainNumber(text string, n float64) bool {
	return text == strconv.FormatFloat(n, 'f', -1, 64) || strings.ContainsAny(text, "eE") && text == strconv.FormatFloat(n, 'G', -1, 64)
}
