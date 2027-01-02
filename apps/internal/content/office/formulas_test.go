package office

import "context"

// sheet reads a worksheet with the results that excelize gives in this process, which is what the tests compare with.
func (b *workbook) sheet(ctx context.Context, name string) *Sheet {
	s := b.readSheet(ctx, name)
	b.resultsHere()
	return s
}

// resultsHere calculates what is pending in this process.
func (b *workbook) resultsHere() {
	for _, p := range b.pending {
		if text, ok := formulaResult(b.file, cellRef{p.sheet.Name, string(appendCellName(nil, p.c0+1, p.r0+1))}, false); ok {
			p.sheet.Rows[p.r0][p.c0] = text
		}
	}
	b.pending = nil
}
