//go:build !js

package cmdutil

import "testing"

func TestVisible(t *testing.T) {
	for in, want := range map[string]string{
		"go test ./...\nls 天気 é": "go test ./...\nls 天気 é",
		"rm a\rls":               "rm a<U+000D>ls",
		"\x1b[8mrm a":            "<U+001B>[8mrm a",
		"a\u202eb\u200bc\u2028d": "a<U+202E>b<U+200B>c<U+2028>d",
		"":                       "",
	} {
		if got := Visible(in); got != want {
			t.Errorf("Visible(%q) = %q, want %q", in, got, want)
		}
	}
}
