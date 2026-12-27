//go:build !js

package modals

import (
	"strings"
	"testing"

	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
)

func TestPass9ContainsFoldASCIIAnchoredParity(t *testing.T) {
	haystacks := []string{
		"",
		"a",
		"Auth Fix 12",
		"Provider 3 Model Sonnet 12",
		"日本語 auth 12",
		"prefix \u212a 12 suffix", // Kelvin sign U+212A lowercases to 'k'
		"prefix \u017fuffix",      // Long s U+017F lowercases to 's'
		"prefix \u0130nfo 12",     // Turkish dotted I U+0130
		"mixed-CASE_path/file.go",
		"café latte",
	}
	needles := []string{
		"",
		"auth",
		"sonnet 12",
		"k 12",
		"suffix",
		"info 12",
		"case_path",
		"file.go",
		"missing",
	}
	for _, h := range haystacks {
		for _, n := range needles {
			anchor := formdata.FindFoldAnchor(n)
			got := formdata.ContainsFoldASCIIAnchored(h, n, anchor)
			want := strings.Contains(strings.ToLower(h), n)
			if got != want {
				t.Errorf("ContainsFoldASCIIAnchored(%q, %q, %d) = %v, want %v", h, n, anchor, got, want)
			}
		}
	}
}
