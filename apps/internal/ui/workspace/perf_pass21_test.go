//go:build !js

package workspace

import (
	"strings"
	"testing"
	"unicode"

	"github.com/yldm-ai/kaji/packages/protocol"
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

func TestPass21NumberAlignParity(t *testing.T) {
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

func TestPass21DiffLanguageForPathAndSwarmTasks(t *testing.T) {
	if got := DiffLanguageForPath("dir/MAIN.GO"); got != "go" {
		t.Fatalf("got %q, want go", got)
	}
	if got := DiffLanguageForPath("dir/App.TSX"); got != "tsx" {
		t.Fatalf("got %q, want tsx", got)
	}
	if got := DiffLanguageForPath("dir/README.MARKDOWN"); got != "markdown" {
		t.Fatalf("got %q, want markdown", got)
	}
	if got := DiffLanguageForPath("dir/file.UNKNOWNEXT"); got != "dir/file.UNKNOWNEXT" {
		t.Fatalf("got %q", got)
	}
	sw := protocol.SwarmInfo{Tasks: []protocol.SwarmTaskState{
		{TaskID: "d1", State: protocol.SwarmStateDone},
		{TaskID: "w1", State: protocol.SwarmStateWaiting, Priority: 1},
		{TaskID: "r1", State: protocol.SwarmStateRunning},
		{TaskID: "w2", State: protocol.SwarmStateWaiting, Priority: 5},
		{TaskID: "w3", State: protocol.SwarmStateWaiting, Priority: 5},
		{TaskID: "r2", State: protocol.SwarmStateRunning},
	}}
	got := SwarmTasks(sw)
	want := []string{"r1", "r2", "w2", "w3", "w1", "d1"}
	for i, id := range want {
		if got[i].TaskID != id {
			t.Fatalf("slot %d: got %s, want %s (full: %+v)", i, got[i].TaskID, id, got)
		}
	}
}
