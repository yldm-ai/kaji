package office

import (
	"maps"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

// nameColumns gives the columns of tables the names that edits type into their headers, and returns the edits with those names. A table keeps the names of its columns next to the cells, and Excel calls a file damaged where the two differ; the names are also in the formulas that use them. As in Excel, a header is always a text, is never empty and no two are the same.
func (a *archive) nameColumns(edits Edits) (Edits, error) {
	part, err := a.main()
	if err != nil || len(edits) == 0 {
		return edits, nil
	}
	book, err := a.xml(part)
	if err != nil {
		return nil, err
	}
	edited := map[string]bool{}
	for key := range edits {
		sheet, _ := splitKey(key)
		edited[sheet] = true
	}
	list := child(book, "sheets")
	if list == nil {
		return edits, nil
	}
	links := a.links(part)
	// renamed has the new names of columns by the old ones, for every table, all names in lower case.
	renamed := map[string]map[string]string{}
	next := edits
	for _, sheet := range list.ChildElements() {
		name := attr(sheet, "name")
		if !edited[name] {
			continue
		}
		for _, l := range a.links(links[relAttr(sheet, "id")].target) {
			if l.kind != "table" {
				continue
			}
			table, err := a.xml(l.target)
			if err != nil {
				return nil, err
			}
			names, headers := nameTable(table, name+"!", edits)
			if len(headers) > 0 && len(next) == len(edits) {
				next = maps.Clone(next)
			}
			maps.Copy(next, headers)
			if len(names) > 0 {
				renamed[strings.ToLower(attr(table, "displayName"))] = names
				a.changed[l.target] = true
			}
		}
	}
	if len(renamed) == 0 {
		return next, nil
	}
	for target, tags := range a.formulaParts(part) {
		if err := a.renameIn(target, tags, renamed); err != nil {
			return nil, err
		}
	}
	return next, nil
}

// formulaParts are the parts of a workbook that hold formulas, with the elements they are in.
func (a *archive) formulaParts(part string) map[string][]string {
	out := map[string][]string{part: {"definedName"}}
	for _, l := range a.links(part) {
		if l.kind != "worksheet" {
			continue
		}
		out[l.target] = []string{"f", "formula", "formula1", "formula2"}
		for _, t := range a.links(l.target) {
			if t.kind == "table" {
				out[t.target] = []string{"calculatedColumnFormula", "totalsRowFormula"}
			}
		}
	}
	return out
}

// renameIn has the formulas of a part use the new names of columns.
func (a *archive) renameIn(part string, tags []string, renamed map[string]map[string]string) error {
	if a.files[part] == nil {
		return nil
	}
	root, err := a.xml(part)
	if err != nil {
		return err
	}
	for _, tag := range tags {
		for _, e := range find(root, tag) {
			old := e.Text()
			if now := renameColumns(old, renamed); now != old {
				e.SetText(now)
				a.changed[part] = true
			}
		}
	}
	return nil
}

// nameTable names the columns of table, on the sheet whose cells' keys start with prefix, as edits say. names are the new names by the old ones in lower case, and headers the edits of the headers with the names they got.
func nameTable(table *etree.Element, prefix string, edits Edits) (names map[string]string, headers Edits) {
	from, _, _ := strings.Cut(attr(table, "ref"), ":")
	col, row, ok := parseCellRefString(from)
	list := child(table, "tableColumns")
	if !ok || list == nil || attr(table, "headerRowCount") == "0" {
		return nil, nil
	}
	columns := list.ChildElements()
	used := map[string]bool{}
	keys := make([]string, len(columns))
	for i, c := range columns {
		keys[i] = prefix + string(appendCellName(nil, col+i, row))
		if _, edited := edits[keys[i]]; !edited {
			used[strings.ToLower(columnName(c))] = true
		}
	}
	names, headers = map[string]string{}, Edits{}
	for i, c := range columns {
		text, edited := edits[keys[i]]
		if !edited {
			continue
		}
		name := strings.TrimPrefix(clean(text), "'")
		if strings.TrimSpace(name) == "" {
			name = "Column" + strconv.Itoa(i+1)
		}
		free := name
		for n := 2; used[strings.ToLower(free)]; n++ {
			free = name + strconv.Itoa(n)
		}
		used[strings.ToLower(free)] = true
		headers[keys[i]] = "'" + free
		if old := columnName(c); old != free {
			names[strings.ToLower(old)] = free
			c.CreateAttr("name", strings.ReplaceAll(escapeCellText(free), "\n", "_x000a_"))
		}
	}
	return names, headers
}

// columnName is the name of a column, in which the file writes a line break as _x000a_.
func columnName(c *etree.Element) string {
	return string(unescapeCellText([]byte(attr(c, "name"))))
}

var columnEscapes = strings.NewReplacer("'", "''", "[", "'[", "]", "']", "#", "'#", "@", "'@")

// renameColumns replaces the names of columns in the references of formula to their table, such as Costs[Price] or Costs[[#This Row],[Price]].
func renameColumns(formula string, renamed map[string]map[string]string) string {
	if strings.IndexByte(formula, '[') < 0 {
		return formula
	}
	var out strings.Builder
	out.Grow(len(formula))
	quoted := false
	for i := 0; i < len(formula); {
		start := i
		for i < len(formula) && inName(formula[i]) {
			i++
		}
		if i > start {
			ident := formula[start:i]
			out.WriteString(ident)
			if !quoted && i < len(formula) && formula[i] == '[' {
				if names := renamed[strings.ToLower(ident)]; names != nil {
					end := closing(formula, i)
					renameInBrackets(&out, formula[i:end], names)
					i = end
				}
			}
			continue
		}
		if formula[i] == '"' {
			quoted = !quoted
		}
		out.WriteByte(formula[i])
		i++
	}
	return out.String()
}

// inName reports whether c can be part of the name of a table.
func inName(c byte) bool {
	return c >= 0x80 || c == '_' || c == '.' || c == '\\' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// closing is the place after the bracket that closes the one at from. An apostrophe takes the meaning from the character after it.
func closing(formula string, from int) int {
	depth := 0
	for i := from; i < len(formula); i++ {
		switch formula[i] {
		case '\'':
			i++
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(formula)
}

// renameInBrackets writes ref with its columns renamed. What stands in the innermost brackets is the name of a column, or a part of the table such as #Headers.
func renameInBrackets(out *strings.Builder, ref string, names map[string]string) {
	from := 0
	for i := 0; i < len(ref); i++ {
		switch ref[i] {
		case '\'':
			i++
		case '[':
			out.WriteString(ref[from : i+1])
			from = i + 1
		case ']':
			inner := ref[from:i]
			if from > 0 && ref[from-1] == '[' && !strings.HasPrefix(inner, "#") {
				if name, ok := names[strings.ToLower(unescapeColumn(inner))]; ok {
					inner = columnEscapes.Replace(name)
				}
			}
			out.WriteString(inner)
			out.WriteByte(']')
			from = i + 1
		}
	}
	out.WriteString(ref[from:])
}

func unescapeColumn(s string) string {
	if strings.IndexByte(s, '\'') < 0 {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' && i+1 < len(s) {
			i++
		}
		out.WriteByte(s[i])
	}
	return out.String()
}
