//go:build !js

package localeenv

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

var names = []string{"LC_ALL", "LC_CTYPE", "LANG"}

func TestCompleteSetsAUTF8Locale(t *testing.T) {
	for _, name := range names {
		t.Setenv(name, "")
	}
	for _, unset := range []bool{false, true} {
		for _, name := range names {
			if os.Setenv(name, ""); unset {
				os.Unsetenv(name)
			}
		}
		if err := Complete(); err != nil {
			t.Fatal(err)
		}
		if got := os.Getenv("LANG"); strings.HasSuffix(got, ".UTF-8") == (runtime.GOOS == "windows") {
			t.Errorf("unset %t: LANG is %q", unset, got)
		}
	}
}

func TestCompleteKeepsTheUsersLocale(t *testing.T) {
	for _, own := range names {
		for _, name := range names {
			t.Setenv(name, "")
		}
		os.Setenv(own, "ja_JP.eucJP")
		if err := Complete(); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if want := map[bool]string{true: "ja_JP.eucJP"}[name == own]; os.Getenv(name) != want {
				t.Errorf("with %s: %s is %q, want %q", own, name, os.Getenv(name), want)
			}
		}
	}
}
