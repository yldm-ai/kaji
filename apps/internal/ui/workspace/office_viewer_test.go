//go:build !js

package workspace

import (
	"strings"
	"testing"
	"unicode"
)

func referenceNumberAlign(text string) string {
	digits := false
	for _, r := range text {
		switch {
		case unicode.IsDigit(r):
			digits = true
		case strings.ContainsRune("+-.,%()/: Ee", r), unicode.Is(unicode.Sc, r):
		default:
			return ""
		}
	}
	if digits {
		return "right"
	}
	return ""
}

func TestNumberAlignAgreesWithTheUnicodeClasses(t *testing.T) {
	// Exhaustive check over every single ASCII byte paired with a digit.
	for b := byte(0); b < 128; b++ {
		s := string([]byte{'1', b})
		if got, want := numberAlign(s), referenceNumberAlign(s); got != want {
			t.Fatalf("byte 0x%02x (%q): got %q, want %q", b, b, got, want)
		}
	}
	cases := []string{"", "   ", "$1,234.56", "€99.50", "¥100", "-42.0%", "1.2e-5", "12:30", "Revenue", "１２３", "£"}
	for _, c := range cases {
		if got, want := numberAlign(c), referenceNumberAlign(c); got != want {
			t.Fatalf("%q: got %q, want %q", c, got, want)
		}
	}
}
