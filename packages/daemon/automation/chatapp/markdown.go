//go:build !js

package chatapp

import (
	"bytes"
	"errors"
	"strings"

	"github.com/go-telegram/bot/models"
	"github.com/mattn/go-runewidth"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// markdown reads the answers of agents. Addresses in the text stay text, because the services find them by themselves.
var markdown = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList)).Parser()

const (
	fence = "```"
	// fenceSpace is what splitMarkdown keeps free in a part for the lines that close a code block and open it again.
	fenceSpace = 64
)

// splitMarkdown is split for text with code blocks: a block that is cut ends in its part and begins again in the next one.
func splitMarkdown(text string, limit int) []string {
	if unitsEnd(text, limit) == len(text) || !strings.Contains(text, fence) {
		return split(text, limit)
	}
	parts := split(text, limit-fenceSpace)
	open := ""
	for i, part := range parts {
		again := open
		for rest := part; len(rest) > 0; {
			var line string
			if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
				line, rest = rest[:nl], rest[nl+1:]
			} else {
				line, rest = rest, ""
			}
			line = strings.TrimSpace(line)
			switch {
			case !strings.HasPrefix(line, fence):
			case open != "":
				open = ""
			case !strings.Contains(line[len(fence):], fence):
				open = line
				if unitsEnd(line, fenceSpace-2*len(fence)) < len(line) {
					open = fence
				}
			}
		}
		if again != "" || open != "" {
			var b strings.Builder
			n := len(part)
			if again != "" {
				n += len(again) + 1
			}
			if open != "" {
				n += 1 + len(fence)
			}
			b.Grow(n)
			if again != "" {
				b.WriteString(again)
				b.WriteByte('\n')
			}
			b.WriteString(part)
			if open != "" {
				b.WriteByte('\n')
				b.WriteString(fence)
			}
			parts[i] = b.String()
		}
	}
	return parts
}

// hasPossibleMarkdown is a conservative zero-alloc pre-filter: it returns false only when
// CommonMark + GFM Table/Strikethrough/TaskList cannot produce any formatted AST node.
func hasPossibleMarkdown(s string) bool {
	i := 0
	n := len(s)
	for i < n {
		// Check line-start constructs (indented code, headings, lists, blockquotes, thematic breaks).
		spaces := 0
		for i < n && s[i] == ' ' {
			spaces++
			i++
		}
		if spaces >= 4 {
			return true
		}
		if i < n && s[i] != '\n' {
			c := s[i]
			switch c {
			case '#', '>', '-', '+', '*', '=', '_', '`', '~', '\t', '[', ']', '<', '|', ':':
				return true
			}
			if c >= '0' && c <= '9' {
				j := i + 1
				for j < n && s[j] >= '0' && s[j] <= '9' && j-i < 9 {
					j++
				}
				if j < n && (s[j] == '.' || s[j] == ')') {
					if j+1 >= n || s[j+1] == ' ' || s[j+1] == '\t' || s[j+1] == '\n' || s[j+1] == '\r' {
						return true
					}
				}
			}
			// Scan the rest of the line for inline triggers.
			for i < n && s[i] != '\n' {
				switch s[i] {
				case '*', '_', '`', '~', '[', ']', '<', '|', '\t':
					return true
				}
				i++
			}
		}
		if i < n && s[i] == '\n' {
			i++
		}
	}
	return false
}

// formatted reports whether text has anything that looks different once its Markdown is shown.
func formatted(doc ast.Node) bool {
	found := false
	_ = ast.Walk(doc, func(n ast.Node, _ bool) (ast.WalkStatus, error) {
		switch n.Kind() {
		case ast.KindDocument, ast.KindParagraph, ast.KindTextBlock, ast.KindText, ast.KindString, ast.KindRawHTML, ast.KindHTMLBlock:
			return ast.WalkContinue, nil
		}
		found = true
		return ast.WalkStop, nil
	})
	return found
}

// telegramBlocks is text in the format of Telegram, or nil when it has none. Pictures and links that Telegram does not open stay words, so an answer neither makes Telegram load a picture nor calls a person.
func telegramBlocks(answer string) []models.InputRichBlock {
	if !hasPossibleMarkdown(answer) {
		return nil
	}
	src := []byte(answer)
	doc := markdown.Parse(text.NewReader(src))
	if !formatted(doc) {
		return nil
	}
	return richBlocks(doc, src)
}

func richBlocks(parent ast.Node, src []byte) []models.InputRichBlock {
	out := make([]models.InputRichBlock, 0, parent.ChildCount())
	add := func(b models.InputRichBlock) { out = append(out, b) }
	paragraph := func(t models.RichText) {
		if len(t.Array) > 0 {
			add(models.InputRichBlock{Type: models.RichBlockTypeParagraph, InputRichBlockParagraph: &models.InputRichBlockParagraph{Text: t}})
		}
	}
	code := func(n ast.Node, language string) {
		if body := strings.TrimRight(string(n.Lines().Value(src)), "\n"); body != "" {
			add(models.InputRichBlock{Type: models.RichBlockTypePreformatted, InputRichBlockPreformatted: &models.InputRichBlockPreformatted{Text: models.RichText{PlainText: body}, Language: language}})
		}
	}
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch n := n.(type) {
		case *ast.Heading:
			if t := richText(n, src); len(t.Array) > 0 {
				add(models.InputRichBlock{Type: models.RichBlockTypeSectionHeading, InputRichBlockSectionHeading: &models.InputRichBlockSectionHeading{Text: t, Size: n.Level}})
			}
		case *ast.FencedCodeBlock:
			code(n, string(n.Language(src)))
		case *ast.CodeBlock:
			code(n, "")
		case *ast.HTMLBlock:
			html := string(n.Lines().Value(src))
			if n.HasClosure() {
				html += string(n.ClosureLine.Value(src))
			}
			paragraph(models.RichText{Array: []models.RichText{{PlainText: strings.TrimRight(html, "\n")}}})
		case *ast.ThematicBreak:
			add(models.InputRichBlock{Type: models.RichBlockTypeDivider, InputRichBlockDivider: &models.InputRichBlockDivider{}})
		case *ast.Blockquote:
			if blocks := richBlocks(n, src); len(blocks) > 0 {
				add(models.InputRichBlock{Type: models.RichBlockTypeBlockQuotation, InputRichBlockBlockQuotation: &models.InputRichBlockBlockQuotation{Blocks: blocks}})
			}
		case *ast.List:
			add(models.InputRichBlock{Type: models.RichBlockTypeList, InputRichBlockList: &models.InputRichBlockList{Items: richItems(n, src)}})
		case *east.Table:
			add(models.InputRichBlock{Type: models.RichBlockTypeTable, InputRichBlockTable: &models.InputRichBlockTable{Cells: richCells(n, src), IsBordered: true}})
		default:
			paragraph(richText(n, src))
		}
	}
	return out
}

func richItems(list *ast.List, src []byte) []models.InputRichBlockListItem {
	items := make([]models.InputRichBlockListItem, 0, list.ChildCount())
	for n := list.FirstChild(); n != nil; n = n.NextSibling() {
		item := models.InputRichBlockListItem{Blocks: richBlocks(n, src)}
		if list.IsOrdered() {
			item.Value, item.Type = list.Start+len(items), "1"
		}
		if first := n.FirstChild(); first != nil {
			if box, ok := first.FirstChild().(*east.TaskCheckBox); ok {
				item.HasCheckbox, item.IsChecked = true, box.IsChecked
			}
		}
		items = append(items, item)
	}
	return items
}

func richCells(table *east.Table, src []byte) [][]models.RichBlockTableCell {
	rows := make([][]models.RichBlockTableCell, 0, table.ChildCount())
	colCount := len(table.Alignments)
	for row := table.FirstChild(); row != nil; row = row.NextSibling() {
		cells := make([]models.RichBlockTableCell, 0, colCount)
		isHeader := row.Kind() == east.KindTableHeader
		for n := row.FirstChild(); n != nil; n = n.NextSibling() {
			cell := models.RichBlockTableCell{IsHeader: isHeader, Align: "left", Valign: "top"}
			if a := table.Alignments[len(cells)]; a == east.AlignRight || a == east.AlignCenter {
				cell.Align = a.String()
			}
			t := richText(n, src)
			if len(t.Array) == 0 {
				t = models.RichText{PlainText: ""}
			}
			cell.Text = &t
			cells = append(cells, cell)
		}
		rows = append(rows, cells)
	}
	return rows
}

// richText is what stands in n, with an empty Array when there is nothing.
func richText(parent ast.Node, src []byte) models.RichText {
	var out []models.RichText
	var plainBuf strings.Builder
	flushPlain := func() {
		if plainBuf.Len() > 0 {
			out = append(out, models.RichText{PlainText: plainBuf.String()})
			plainBuf.Reset()
		}
	}
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch n := n.(type) {
		case *ast.CodeSpan:
			flushPlain()
			out = append(out, models.RichText{Type: models.RichTextTypeCode, RichTextCode: &models.RichTextCode{Text: models.RichText{PlainText: plainText(n, src)}}})
		case *ast.Emphasis:
			flushPlain()
			if n.Level == 2 {
				out = append(out, models.RichText{Type: models.RichTextTypeBold, RichTextBold: &models.RichTextBold{Text: richText(n, src)}})
			} else {
				out = append(out, models.RichText{Type: models.RichTextTypeItalic, RichTextItalic: &models.RichTextItalic{Text: richText(n, src)}})
			}
		case *east.Strikethrough:
			flushPlain()
			out = append(out, models.RichText{Type: models.RichTextTypeStrikethrough, RichTextStrikethrough: &models.RichTextStrikethrough{Text: richText(n, src)}})
		case *ast.Link:
			if webLink(n.Destination) {
				if t := richText(n, src); len(t.Array) > 0 {
					flushPlain()
					out = append(out, models.RichText{Type: models.RichTextTypeURL, RichTextURL: &models.RichTextURL{Text: t, URL: string(n.Destination)}})
					continue
				}
			}
			writePlainNode(&plainBuf, n, src)
		default:
			writePlainNode(&plainBuf, n, src)
		}
	}
	flushPlain()
	return models.RichText{Array: out}
}

func webLink(to []byte) bool {
	if len(to) < 7 {
		return false
	}
	if (to[0] != 'h' && to[0] != 'H') ||
		(to[1] != 't' && to[1] != 'T') ||
		(to[2] != 't' && to[2] != 'T') ||
		(to[3] != 'p' && to[3] != 'P') {
		return false
	}
	if to[4] == ':' && to[5] == '/' && to[6] == '/' {
		return true
	}
	return len(to) >= 8 && (to[4] == 's' || to[4] == 'S') && to[5] == ':' && to[6] == '/' && to[7] == '/'
}

// plainText is what stands in n without its formatting. An address that the words do not show follows them.
func plainText(parent ast.Node, src []byte) string {
	var b strings.Builder
	writePlainText(&b, parent, src)
	return b.String()
}

func writePlainText(b *strings.Builder, parent ast.Node, src []byte) {
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		writePlainNode(b, n, src)
	}
}

func writePlainAddress(b *strings.Builder, n ast.Node, to, src []byte) {
	words := plainText(n, src)
	if words == "" || (len(words) == len(to) && words == string(to)) {
		b.Write(to)
		return
	}
	b.WriteString(words)
	b.WriteString(" (")
	b.Write(to)
	b.WriteByte(')')
}

func writePlainNode(b *strings.Builder, n ast.Node, src []byte) {
	switch n := n.(type) {
	case *ast.Text:
		s := n.Value(src)
		if !n.IsRaw() && (bytes.IndexByte(s, '\\') >= 0 || bytes.IndexByte(s, '&') >= 0) {
			s = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(s)))
		}
		b.Write(s)
		if n.SoftLineBreak() || n.HardLineBreak() {
			b.WriteByte('\n')
		}
	case *ast.String:
		b.Write(n.Value)
	case *ast.CodeSpan:
		raw := plainText(n, src)
		if strings.IndexByte(raw, '\n') >= 0 {
			b.WriteString(strings.ReplaceAll(raw, "\n", " "))
		} else {
			b.WriteString(raw)
		}
	case *ast.RawHTML:
		b.Write(n.Segments.Value(src))
	case *ast.AutoLink:
		b.Write(n.Label(src))
	case *ast.Link:
		writePlainAddress(b, n, n.Destination, src)
	case *ast.Image:
		writePlainAddress(b, n, n.Destination, src)
	case *east.TaskCheckBox:
	default:
		writePlainText(b, n, src)
	}
}

// asMarkdown is text for a service that takes Markdown, with each line on a line of its own, and false when text has no formatting or something that the service would not show as it is meant. Pictures, HTML and links that are no web address are never sent as formatting: they would let an answer load a picture, call a person or put words into the mouth of whoever presses them.
func asMarkdown(answer string, shows func(n ast.Node, src []byte) bool) (string, bool) {
	md, _, _, ok := asMarkdownDoc(answer, shows)
	return md, ok
}

// asMarkdownWithTitle formats answer as Markdown and extracts its firstWords title from the same parsed AST, avoiding a second goldmark parse.
func asMarkdownWithTitle(answer string, shows func(n ast.Node, src []byte) bool, titleLimit int) (string, string, bool) {
	md, doc, src, ok := asMarkdownDoc(answer, shows)
	if !ok {
		return "", "", false
	}
	return md, firstWordsFromDoc(doc, src, titleLimit), true
}

func asMarkdownDoc(answer string, shows func(n ast.Node, src []byte) bool) (string, ast.Node, []byte, bool) {
	if !hasPossibleMarkdown(answer) {
		return "", nil, nil, false
	}
	src := []byte(answer)
	doc := markdown.Parse(text.NewReader(src))
	if !formatted(doc) {
		return "", nil, nil, false
	}
	var b strings.Builder
	last := 0
	err := ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		ok := true
		switch n := n.(type) {
		case *ast.Text:
			if end := n.Segment.Stop; n.SoftLineBreak() && end >= last && end <= len(answer) {
				if b.Cap() == 0 {
					b.Grow(len(answer) + 16)
				}
				b.WriteString(answer[last:end])
				b.WriteString("  ")
				last = end
			}
		case *ast.Link:
			ok = webLink(n.Destination)
		case *ast.Heading:
			// One underlined with = or - is not known to either service.
			ok = n.Pos() >= 0 && strings.HasPrefix(answer[n.Pos():], "#")
		case *ast.Image, *ast.RawHTML, *ast.HTMLBlock, *ast.CodeBlock:
			ok = false
		}
		if !ok || !shows(n, src) {
			return ast.WalkStop, errNotShown
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return "", nil, nil, false
	}
	if last == 0 {
		return answer, doc, src, true
	}
	b.WriteString(answer[last:])
	return b.String(), doc, src, true
}

var errNotShown = errors.New("not shown")

// dingtalkShows reports whether n is among what DingTalk names for its Markdown. Code, tables and struck words are not.
func dingtalkShows(n ast.Node, src []byte) bool {
	switch n := n.(type) {
	case *ast.Document, *ast.Paragraph, *ast.TextBlock, *ast.Text, *ast.String, *ast.Heading, *ast.Emphasis, *ast.Blockquote, *ast.List, *ast.ListItem, *ast.ThematicBreak:
		return true
	case *ast.Link:
		return n.Reference == nil
	case *ast.CodeSpan:
		// A word between its marks reads well, as long as nothing in it is taken for formatting.
		return !strings.ContainsAny(plainText(n, src), "*_[]<>#`~")
	}
	return false
}

// firstWords is the beginning of an answer in one line, for the list of conversations.
func firstWords(answer string, limit int) string {
	src := []byte(answer)
	doc := markdown.Parse(text.NewReader(src))
	return firstWordsFromDoc(doc, src, limit)
}

func firstWordsFromDoc(doc ast.Node, src []byte, limit int) string {
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if line := strings.Join(strings.Fields(plainText(n, src)), " "); line != "" {
			return line[:unitsEnd(line, limit)]
		}
	}
	return ""
}

// discordMarkdown is answer in the Markdown that Discord shows: it has no tables, which become text in columns, and only three levels of headings.
func discordMarkdown(answer string) string {
	if !strings.Contains(answer, "####") && strings.IndexByte(answer, '|') < 0 {
		return answer
	}
	src := []byte(answer)
	doc := markdown.Parse(text.NewReader(src))
	var b strings.Builder
	last := 0
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		switch n := n.(type) {
		case *ast.Heading:
			// The words of a heading of the other kind, underlined with = or -, have no # before them.
			start := n.Pos()
			if n.Level > 3 && start >= last && hasNHashes(answer[start:], n.Level) {
				if b.Cap() == 0 {
					b.Grow(len(answer))
				}
				b.WriteString(answer[last:start])
				b.WriteString("###")
				last = start + n.Level
			}
		case *east.Table:
			start := lineStart(answer, n.FirstChild().Pos())
			end := lineEnd(answer, n.LastChild().Pos())
			if n.ChildCount() == 1 {
				// The line below the header is no row.
				end = lineEnd(answer, min(end+1, len(answer)))
			}
			columns := textColumns(n, src)
			if start < last || strings.Contains(columns, fence) {
				continue
			}
			if b.Cap() == 0 {
				b.Grow(len(answer) + len(columns) + 8)
			}
			b.WriteString(answer[last:start])
			b.WriteString(fence)
			b.WriteByte('\n')
			b.WriteString(columns)
			b.WriteString(fence)
			last = end
		}
	}
	if last == 0 {
		return answer
	}
	b.WriteString(answer[last:])
	return b.String()
}

func hasNHashes(s string, n int) bool {
	if len(s) < n {
		return false
	}
	for i := 0; i < n; i++ {
		if s[i] != '#' {
			return false
		}
	}
	return true
}

func lineStart(s string, i int) int { return strings.LastIndexByte(s[:i], '\n') + 1 }

func lineEnd(s string, i int) int {
	if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(s)
}

// textColumns is a table in letters of one width, with a line below its header.
func textColumns(table *east.Table, src []byte) string {
	cols := len(table.Alignments)
	rowCount := table.ChildCount()
	rows := make([][]string, 0, rowCount)
	widths := make([][]int, 0, rowCount)
	colWidth := make([]int, cols)
	for row := table.FirstChild(); row != nil; row = row.NextSibling() {
		cells := make([]string, 0, cols)
		cw := make([]int, 0, cols)
		for n := row.FirstChild(); n != nil; n = n.NextSibling() {
			cell := plainText(n, src)
			w := runewidth.StringWidth(cell)
			idx := len(cells)
			if idx < len(colWidth) && w > colWidth[idx] {
				colWidth[idx] = w
			}
			cells = append(cells, cell)
			cw = append(cw, w)
		}
		rows = append(rows, cells)
		widths = append(widths, cw)
	}
	lineEst := 0
	for _, w := range colWidth {
		lineEst += w + 2
	}
	var b strings.Builder
	b.Grow((rowCount + 1) * (lineEst + 1))
	lineBuf := make([]byte, 0, lineEst+16)
	appendSpaces := func(dst []byte, n int) []byte {
		for range n {
			dst = append(dst, ' ')
		}
		return dst
	}
	writeRow := func(cells []string, cw []int) {
		lineBuf = lineBuf[:0]
		for i, cell := range cells {
			if i > 0 {
				lineBuf = append(lineBuf, ' ', ' ')
			}
			pad := colWidth[i] - cw[i]
			if table.Alignments[i] == east.AlignRight {
				if pad > 0 {
					lineBuf = appendSpaces(lineBuf, pad)
				}
				lineBuf = append(lineBuf, cell...)
			} else {
				lineBuf = append(lineBuf, cell...)
				if pad > 0 {
					lineBuf = appendSpaces(lineBuf, pad)
				}
			}
		}
		end := len(lineBuf)
		for end > 0 && lineBuf[end-1] == ' ' {
			end--
		}
		b.Write(lineBuf[:end])
		b.WriteByte('\n')
	}
	writeRow(rows[0], widths[0])
	// Separator rule row below header.
	lineBuf = lineBuf[:0]
	for i, w := range colWidth {
		if i > 0 {
			lineBuf = append(lineBuf, ' ', ' ')
		}
		for range w {
			lineBuf = append(lineBuf, '-')
		}
	}
	end := len(lineBuf)
	for end > 0 && lineBuf[end-1] == ' ' {
		end--
	}
	b.Write(lineBuf[:end])
	b.WriteByte('\n')
	for i := 1; i < len(rows); i++ {
		writeRow(rows[i], widths[i])
	}
	return b.String()
}
