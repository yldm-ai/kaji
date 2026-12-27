package protocol

import (
	"strings"
	"unicode"
)

// ToolLabel is name as people read it. Agents call the tool of an MCP server mcp__server__tool, which becomes the tool in words and its server: "Take screenshot · browser". Every other name stays as it is. Rules, matching and the wire keep the name itself.
func ToolLabel(name string) string {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return name
	}
	server, tool, _ := strings.Cut(rest, "__")
	words := toolWords(tool)
	if server == "" || words == "" {
		return name
	}
	return words + " · " + server
}

// toolWords splits take_screenshot, take-screenshot, page.open and takeScreenshot into words.
func toolWords(tool string) string {
	var b strings.Builder
	b.Grow(len(tool) + 4)
	var last rune
	gap := false
	for _, r := range tool {
		if r == '_' || r == '-' || r == '.' || r == '/' || unicode.IsSpace(r) {
			gap = true
			continue
		}
		switch {
		case b.Len() == 0:
			r = unicode.ToUpper(r)
		case gap || unicode.IsUpper(r) && unicode.IsLower(last):
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		last, gap = r, false
	}
	return b.String()
}
