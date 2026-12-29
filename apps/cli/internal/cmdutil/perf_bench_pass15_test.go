//go:build !js

package cmdutil

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func BenchmarkWriteTableWide(b *testing.B) {
	headers := []string{"SESSION ID", "STATUS", "PROVIDER", "MODEL", "WORKSPACE", "TITLE"}
	rows := make([][]string, 200)
	for i := range rows {
		rows[i] = []string{
			fmt.Sprintf("se-%06d", i),
			"idle",
			"claude",
			"claude-sonnet-4-5",
			fmt.Sprintf("ws-%04d", i%20),
			fmt.Sprintf("修复登录模块问题 #%d 并补充集成测试", i),
		}
	}
	var buf bytes.Buffer
	buf.Grow(32 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		writeTable(&buf, headers, rows)
	}
}

func BenchmarkToYAML(b *testing.B) {
	sessions := makeBenchmarkSessions(200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := ToYAML(sessions)
		if err != nil || len(out) == 0 {
			b.Fatalf("ToYAML failed: %v", err)
		}
	}
}

func BenchmarkPlainTextClean(b *testing.B) {
	s := strings.Repeat("Investigated the root cause across handlers and updated the cache layer.\n", 8)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := PlainText(s); len(out) != len(s) {
			b.Fatalf("unexpected len: %d", len(out))
		}
	}
}

func BenchmarkVisibleClean(b *testing.B) {
	s := strings.Repeat("go test -race -count=1 ./internal/cmdutil ./internal/sessioncmd\n", 8)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := Visible(s); len(out) != len(s) {
			b.Fatalf("unexpected len: %d", len(out))
		}
	}
}
