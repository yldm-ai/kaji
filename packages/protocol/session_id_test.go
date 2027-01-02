package protocol

import (
	"strings"
	"testing"
)

func TestSessionIDPrefix(t *testing.T) {
	for host, want := range map[string]string{
		"pve3":                   "pve3-se-",
		"Build Server":           "build-server-se-",
		" Evan's MacBook (Pro) ": "evan-s-macbook-pro-se-",
		"build.example.com":      "build-example-com-se-",
		"a/../b~^:c":             "a-b-c-se-",
		"书房的电脑":                  "se-",
		"":                       "se-",
		strings.Repeat("x", 200): strings.Repeat("x", sessionIDHostMax) + "-se-",
	} {
		if got := SessionIDPrefix(host); got != want {
			t.Errorf("SessionIDPrefix(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestSessionIDMatches(t *testing.T) {
	for _, c := range []struct {
		id, ref string
		want    bool
	}{
		{"pve3-se-1a2b3c4d", "pve3-se-1a2b3c4d", true},
		{"pve3-se-1a2b3c4d", "pve3-se-1a", true},
		{"pve3-se-1a2b3c4d", "1a2b", true},
		{"pve3-se-1a2b3c4d", "se-1a2b", true},
		{"se-se-1a2b3c4d", "1a2b", true},
		{"se-1a2b3c4d", "1a2b", true},
		{"se-1a2b3c4d", "se-1a2b", true},
		{"pve3-se-1a2b3c4d", "2b3c", false},
		{"pve3-se-1a2b3c4d", "se-", false},
		{"pve3-se-1a2b3c4d", "", false},
	} {
		if got := SessionIDMatches(c.id, c.ref); got != c.want {
			t.Errorf("SessionIDMatches(%q, %q) = %v", c.id, c.ref, got)
		}
	}
	for ref, want := range map[string]bool{"se-1a": true, "pve3-se-1a": true, "ws-1a": false, "Parent work": false} {
		if IsSessionID(ref) != want {
			t.Errorf("IsSessionID(%q) = %v", ref, !want)
		}
	}
}
