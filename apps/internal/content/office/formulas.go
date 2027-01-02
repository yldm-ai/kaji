package office

import (
	"strings"

	"github.com/xuri/excelize/v2"
)

// cellRef names a cell with a formula to calculate.
type cellRef struct{ Sheet, Cell string }

// calcCell calculates one cell. Nothing can interrupt it, and it can take all the memory there is. Tests put something else here.
var calcCell = (*excelize.File).CalcCellValue

// formulaResult returns what the formula in c gives, unformatted with raw. It reports false for a formula that gives nothing to show, not even an error value.
func formulaResult(f *excelize.File, c cellRef, raw bool) (string, bool) {
	var opts []excelize.Options
	if raw {
		opts = append(opts, rawValues)
	}
	text, err := calcCell(f, c.Sheet, c.Cell, opts...)
	return text, err == nil || strings.HasPrefix(text, "#")
}
