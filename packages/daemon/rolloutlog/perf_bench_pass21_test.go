//go:build !js

package rolloutlog

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkRolloutLog_Read200(b *testing.B) {
	home := b.TempDir()
	for i := range 200 {
		if err := Append(home, protocol.HookRolloutDone, protocol.HookRollout{
			Commit:  fmt.Sprintf("%040x", i+1),
			Version: fmt.Sprintf("0.2.3.%d", i),
			Hosts:   []protocol.RolloutHost{{Name: "host-a", State: protocol.RolloutHostLive, Version: fmt.Sprintf("0.2.3.%d", i)}},
			Nodes:   []protocol.HookRolloutNode{{Detail: "rolled cleanly"}},
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		events, err := Read(home)
		if err != nil || len(events) != 200 {
			b.Fatalf("Read = %d, %v", len(events), err)
		}
	}
}

func BenchmarkRolloutLog_LastRunes(b *testing.B) {
	short := "build succeeded cleanly in 4.2s"
	long := strings.Repeat("compiling module output line with diagnostics\n", 120) + "fatal error: missing symbol"

	b.Run("Short", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := lastRunes(short, maxError); got != short {
				b.Fatalf("got=%q", got)
			}
		}
	})
	b.Run("Long", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := lastRunes(long, maxError); len(got) == 0 {
				b.Fatal("empty")
			}
		}
	})
}

func TestLastRunesParity(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"", 5, ""},
		{"abc", 5, "abc"},
		{"abc", 3, "abc"},
		{"abcd", 3, "…bcd"},
		{"你好世界", 4, "你好世界"},
		{"你好世界", 3, "…好世界"},
		{"a你好世界", 4, "…你好世界"},
		{"abc", 0, "…"},
		{"", 0, ""},
	}
	for _, tc := range cases {
		if got := lastRunes(tc.in, tc.n); got != tc.want {
			t.Errorf("lastRunes(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}
