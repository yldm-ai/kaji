package forms

import (
	"strings"
	"testing"
)

func TestContainsFoldASCIIAnchoredParity(t *testing.T) {
	haystacks := []string{
		"",
		"a",
		"A",
		"abc",
		"ABC",
		"Workspace 0042 · feat/ws-0042 · Project 02",
		"fix auth token refresh in gateway",
		"FIX AUTH TOKEN REFRESH IN GATEWAY",
		"aaaaab",
		"AAAAAB",
		"aAaAaAb",
		"Kelvin \u212a test",
		"Turkish \u0130stanbul",
		"Long s \u017f test",
		"café Café 日本語 Workspace",
		"prefix-AUTH",
		"AUTH-suffix",
		"midAuthMid",
		"short",
	}
	needles := []string{
		"",
		"a",
		"b",
		"k",
		"i",
		"s",
		"z",
		"auth",
		"fix",
		"token",
		"aaab",
		"workspace",
		"feat/ws-0042",
		"fix auth",
		"gateway",
		"midauthmid",
		"prefix-auth",
		"auth-suffix",
		"nonexistent",
		"very long needle exceeding haystack length",
	}
	for _, s := range haystacks {
		for _, needle := range needles {
			anchor := FindFoldAnchor(needle)
			got := ContainsFoldASCIIAnchored(s, needle, anchor)
			want := strings.Contains(strings.ToLower(s), needle)
			if got != want {
				t.Errorf("ContainsFoldASCIIAnchored(%q, %q, %d) = %v, want %v", s, needle, anchor, got, want)
			}
			if got2 := ContainsFoldLower(s, needle); got2 != want {
				t.Errorf("ContainsFoldLower(%q, %q) = %v, want %v", s, needle, got2, want)
			}
		}
	}
}
