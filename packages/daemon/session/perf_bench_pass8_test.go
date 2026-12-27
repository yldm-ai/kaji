//go:build !js

package session

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func ruleKeyBaseline(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func TestPass8SessionParity(t *testing.T) {
	inputs := []string{
		"",
		"   ",
		"always run tests",
		"  Always\n\tRUN   Tests!  ",
		"UPPERCASE\u00a0Mixed\tCase",
		"ÜBER  straße",
	}
	for _, in := range inputs {
		if got, want := ruleKey(in), ruleKeyBaseline(in); got != want {
			t.Fatalf("ruleKey(%q) = %q, want %q", in, got, want)
		}
	}

	waits := []*protocol.SessionWaitingOn{
		nil,
		{},
		{SessionIDs: []string{}},
		{SessionIDs: []string{"s1", "s2"}, Subagents: 1, Lock: "build"},
		{SessionIDs: []string{"s1", "s2"}, Subagents: 1, Lock: "build"},
		{SessionIDs: []string{"s1", "s3"}, Subagents: 1, Lock: "build"},
	}
	for i, a := range waits {
		for j, b := range waits {
			want := reflect.DeepEqual(a, b)
			if got := waitingOnEqual(a, b); got != want {
				t.Fatalf("waitingOnEqual(%d, %d) = %v, want %v", i, j, got, want)
			}
		}
	}
}

func BenchmarkRuleKey_Pass8(b *testing.B) {
	clean := "always run go test before opening a pull request"
	dirty := "  Always\n  Run   Go Test   Before Opening A Pull Request  "
	b.Run("Clean_Optimized", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = ruleKey(clean)
		}
	})
	b.Run("Clean_Baseline", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = ruleKeyBaseline(clean)
		}
	})
	b.Run("Dirty_Optimized", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = ruleKey(dirty)
		}
	})
	b.Run("Dirty_Baseline", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = ruleKeyBaseline(dirty)
		}
	})
}
