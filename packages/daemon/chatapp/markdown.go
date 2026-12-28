//go:build !js

package chatapp

import (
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
		for line := range strings.Lines(part) {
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
		if again != "" {
			part = again + "\n" + part
		}
		if open != "" {
			part += "\n" + fence
		}
		parts[i] = part
	}
	return parts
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
	src := []byte(answer)
	doc := markdown.Parse(text.NewReader(src))
	if !formatted(doc) {
		return nil
	}
	return richBlocks(doc, src)
}

func richBlocks(parent ast.Node, src []byte) []models.InputRichBlock {
	var out []models.InputRichBlock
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
	var items []models.InputRichBlockListItem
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
	var rows [][]models.RichBlockTableCell
	for row := table.FirstChild(); row != nil; row = row.NextSibling() {
		var cells []models.RichBlockTableCell
		for n := row.FirstChild(); n != nil; n = n.NextSibling() {
			cell := models.RichBlockTableCell{IsHeader: row.Kind() == east.KindTableHeader, Align: "left", Valign: "top"}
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
	plain := func(s string) {
		if s == "" {
			return
		}
		if i := len(out) - 1; i >= 0 && out[i].Type == "" && out[i].Array == nil {
			out[i].PlainText += s
			return
		}
		out = append(out, models.RichText{PlainText: s})
	}
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch n := n.(type) {
		case *ast.CodeSpan:
			out = append(out, models.RichText{Type: models.RichTextTypeCode, RichTextCode: &models.RichTextCode{Text: models.RichText{PlainText: plainText(n, src)}}})
		case *ast.Emphasis:
			if n.Level == 2 {
				out = append(out, models.RichText{Type: models.RichTextTypeBold, RichTextBold: &models.RichTextBold{Text: richText(n, src)}})
			} else {
				out = append(out, models.RichText{Type: models.RichTextTypeItalic, RichTextItalic: &models.RichTextItalic{Text: richText(n, src)}})
			}
		case *east.Strikethrough:
			out = append(out, models.RichText{Type: models.RichTextTypeStrikethrough, RichTextStrikethrough: &models.RichTextStrikethrough{Text: richText(n, src)}})
		case *ast.Link:
			if t := richText(n, src); len(t.Array) > 0 && webLink(n.Destination) {
				out = append(out, models.RichText{Type: models.RichTextTypeURL, RichTextURL: &models.RichTextURL{Text: t, URL: string(n.Destination)}})
				continue
			}
			plain(plainNode(n, src))
		default:
			plain(plainNode(n, src))
		}
	}
	return models.RichText{Array: out}
}

func webLink(to []byte) bool {
	s := strings.ToLower(string(to))
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// plainText is what stands in n without its formatting. An address that the words do not show follows them.
func plainText(parent ast.Node, src []byte) string {
	var b strings.Builder
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		b.WriteString(plainNode(n, src))
	}
	return b.String()
}

func plainNode(n ast.Node, src []byte) string {
	address := func(to []byte) string {
		words := plainText(n, src)
		if words == "" || words == string(to) {
			return string(to)
		}
		return words + " (" + string(to) + ")"
	}
	switch n := n.(type) {
	case *ast.Text:
		s := n.Value(src)
		if !n.IsRaw() {
			s = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(s)))
		}
		if n.SoftLineBreak() || n.HardLineBreak() {
			return string(s) + "\n"
		}
		return string(s)
	case *ast.String:
		return string(n.Value)
	case *ast.CodeSpan:
		return strings.ReplaceAll(plainText(n, src), "\n", " ")
	case *ast.RawHTML:
		return string(n.Segments.Value(src))
	case *ast.AutoLink:
		return string(n.Label(src))
	case *ast.Link:
		return address(n.Destination)
	case *ast.Image:
		return address(n.Destination)
	case *east.TaskCheckBox:
		return ""
	}
	return plainText(n, src)
}

// asMarkdown is text for a service that takes Markdown, with each line on a line of its own, and false when text has no formatting or something that the service would not show as it is meant. Pictures, HTML and links that are no web address are never sent as formatting: they would let an answer load a picture, call a person or put words into the mouth of whoever presses them.
func asMarkdown(answer string, shows func(n ast.Node, src []byte) bool) (string, bool) {
	src := []byte(answer)
	doc := markdown.Parse(text.NewReader(src))
	if !formatted(doc) {
		return "", false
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
				b.WriteString(answer[last:end] + "  ")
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
		return "", false
	}
	return b.String() + answer[last:], true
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
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if line := strings.Join(strings.Fields(plainText(n, src)), " "); line != "" {
			return line[:unitsEnd(line, limit)]
		}
	}
	return ""
}

// discordMarkdown is answer in the Markdown that Discord shows: it has no tables, which become text in columns, and only three levels of headings.
func discordMarkdown(answer string) string {
	src := []byte(answer)
	doc := markdown.Parse(text.NewReader(src))
	var b strings.Builder
	last := 0
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		switch n := n.(type) {
		case *ast.Heading:
			// The words of a heading of the other kind, underlined with = or -, have no # before them.
			start := n.Pos()
			if marks := strings.Repeat("#", n.Level); n.Level > 3 && start >= last && strings.HasPrefix(answer[start:], marks) {
				b.WriteString(answer[last:start] + "###")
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
			b.WriteString(answer[last:start] + fence + "\n" + columns + fence)
			last = end
		}
	}
	b.WriteString(answer[last:])
	return b.String()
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
	var rows [][]string
	width := make([]int, len(table.Alignments))
	for row := table.FirstChild(); row != nil; row = row.NextSibling() {
		var cells []string
		for n := row.FirstChild(); n != nil; n = n.NextSibling() {
			cell := plainText(n, src)
			width[len(cells)] = max(width[len(cells)], runewidth.StringWidth(cell))
			cells = append(cells, cell)
		}
		rows = append(rows, cells)
	}
	var b strings.Builder
	line := func(cells []string) {
		var out []string
		for i, cell := range cells {
			if table.Alignments[i] == east.AlignRight {
				out = append(out, runewidth.FillLeft(cell, width[i]))
			} else {
				out = append(out, runewidth.FillRight(cell, width[i]))
			}
		}
		b.WriteString(strings.TrimRight(strings.Join(out, "  "), " ") + "\n")
	}
	line(rows[0])
	rule := make([]string, len(width))
	for i, w := range width {
		rule[i] = strings.Repeat("-", w)
	}
	line(rule)
	for _, cells := range rows[1:] {
		line(cells)
	}
	return b.String()
}
