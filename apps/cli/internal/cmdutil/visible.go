//go:build !js

package cmdutil

import (
	"fmt"
	"strings"
	"unicode"
)

// Visible writes out as <U+XXXX> what a terminal would act on or not show, apart from line breaks. It is for text that somebody decides over, where nothing may hide a part of it.
func Visible(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 0x20 && c < 0x7f) || c == '\n' {
			continue
		}
		clean = false
		break
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || unicode.IsGraphic(r) {
			b.WriteRune(r)
			continue
		}
		fmt.Fprintf(&b, "<U+%04X>", r)
	}
	return b.String()
}
