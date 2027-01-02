//go:build !((darwin && !ios) || (linux && !android) || windows)

package office

import "context"

// AnswerFormulas is for programs on computers: phones and browsers let no program start another.
func AnswerFormulas() bool { return false }

// calculate works out cells until ctx ends and gives show each result with the index of its cell. Here it happens in the app itself, so ctx counts only between two formulas and nothing bounds their memory.
func (b *workbook) calculate(ctx context.Context, cells []cellRef, raw bool, show func(i int, text string)) {
	for i, c := range cells {
		if ctx.Err() != nil {
			return
		}
		f, err := b.ensureExcelize()
		if err != nil {
			return
		}
		if text, ok := formulaResult(f, c, raw); ok {
			show(i, text)
		}
	}
}
