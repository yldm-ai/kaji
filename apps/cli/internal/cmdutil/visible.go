//go:build !js

package cmdutil

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const hexUpper = "0123456789ABCDEF"

func appendVisibleCodepoint(dst []byte, r rune) []byte {
	dst = append(dst, '<', 'U', '+')
	v := uint32(r)
	var digits [8]byte
	n := 0
	for v > 0 || n < 4 {
		digits[n] = hexUpper[v&0xf]
		v >>= 4
		n++
	}
	for i := n - 1; i >= 0; i-- {
		dst = append(dst, digits[i])
	}
	return append(dst, '>')
}

// isFastGraphic reports true for common contiguous BMP graphic ranges (CJK Unified Ideographs, Hiragana, Katakana, Hangul Syllables) to avoid binary-searching unicode.GraphicRanges on every CJK rune.
func isFastGraphic(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3041 && r <= 0x3096) ||
		(r >= 0x30A1 && r <= 0x30FA) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xFF01 && r <= 0xFF60)
}

// Visible writes out as <U+XXXX> what a terminal would act on or not show, apart from line breaks. It is for text that somebody decides over, where nothing may hide a part of it.
func Visible(s string) string {
	firstBad := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 0x20 && c < 0x7f) || c == '\n' {
			continue
		}
		firstBad = i
		break
	}
	if firstBad < 0 {
		return s
	}
	if s[firstBad] >= utf8.RuneSelf {
		// Scan remaining bytes allowing printable Unicode without allocating when all runes are graphic.
		i := firstBad
		firstBad = -1
		for i < len(s) {
			c := s[i]
			if (c >= 0x20 && c < 0x7f) || c == '\n' {
				i++
				continue
			}
			if c < utf8.RuneSelf {
				firstBad = i
				break
			}
			r, size := utf8.DecodeRuneInString(s[i:])
			if !isFastGraphic(r) && !unicode.IsGraphic(r) {
				firstBad = i
				break
			}
			i += size
		}
		if firstBad < 0 {
			return s
		}
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	b.WriteString(s[:firstBad])
	var codeBuf [12]byte
	rest := s[firstBad:]
	spanStart := 0
	for i := 0; i < len(rest); {
		c := rest[i]
		if (c >= 0x20 && c < 0x7f) || c == '\n' {
			i++
			continue
		}
		r, size := rune(c), 1
		if c >= utf8.RuneSelf {
			r, size = utf8.DecodeRuneInString(rest[i:])
			if isFastGraphic(r) || unicode.IsGraphic(r) {
				i += size
				continue
			}
		}
		if i > spanStart {
			b.WriteString(rest[spanStart:i])
		}
		b.Write(appendVisibleCodepoint(codeBuf[:0], r))
		i += size
		spanStart = i
	}
	if spanStart < len(rest) {
		b.WriteString(rest[spanStart:])
	}
	return b.String()
}
