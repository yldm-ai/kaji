package state

import (
	"strings"
	"unicode"
)

// longestTicks is the length of the longest run of backticks in text.
func longestTicks(text string) int {
	longest, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return longest
}

// CodeSpan writes text that somebody else made, such as a page, into one line of a message as code of at most limit bytes. The text cannot end the code: the fence is longer than any run of backticks in it, and line breaks and control characters become spaces.
func CodeSpan(text string, limit int) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if text == "" {
		return ""
	}
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "") + "…"
	}
	pad := ""
	if text[0] == '`' || text[len(text)-1] == '`' {
		pad = " "
	}
	fence := strings.Repeat("`", longestTicks(text)+1)
	return fence + pad + text + pad + fence
}

// CodeBlock writes text that somebody else made as a code block, whose fence is longer than any run of backticks in the text.
func CodeBlock(language, text string) string {
	fence := strings.Repeat("`", max(3, longestTicks(text)+1))
	return fence + language + "\n" + text + "\n" + fence
}
