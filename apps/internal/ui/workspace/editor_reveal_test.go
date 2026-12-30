//go:build !js

package workspace

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestUtf16LenAgreesWithTheEncoder(t *testing.T) {
	// utf16Len parity vs utf16.Encode([]rune(s)).
	for _, s := range []string{"", "hello world", "func 水() {}", "emoji 🚀🔥 end", strings.Repeat("a", 40) + "🎯"} {
		if got, want := Utf16Len(s), len(utf16.Encode([]rune(s))); got != want {
			t.Errorf("utf16Len(%q) = %d, want %d", s, got, want)
		}
	}
}
