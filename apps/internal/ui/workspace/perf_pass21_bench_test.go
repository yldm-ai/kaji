//go:build !js

package workspace

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkOfficeNumberAlign_1000Cells(b *testing.B) {
	samples := []string{
		"$1,234.56",
		"-42.0%",
		"(9,876.54)",
		"2026/12/30",
		"1.25e+08",
		"€499.99",
		"Revenue Q4",
		"Status: Active",
		"internal/ui/workspace/office_viewer.go",
		"",
	}
	cells := make([]string, 1000)
	for i := range cells {
		cells[i] = samples[i%len(samples)]
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		right := 0
		for _, s := range cells {
			if numberAlign(s) == "right" {
				right++
			}
		}
		if right == 0 {
			b.Fatal("expected numeric cells")
		}
	}
}

func BenchmarkDiffLanguageForPath_MixedCase(b *testing.B) {
	paths := []string{
		"apps/internal/ui/workspace/DIFF_FILES.GO",
		"web/components/App.TSX",
		"docs/README.MD",
		"config/settings.JSON",
		"deploy/schema.SQL",
		"scripts/build.SH",
		"src/main.rs",
		"Makefile",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, p := range paths {
			if DiffLanguageForPath(p) == "" {
				b.Fatal("empty")
			}
		}
	}
}

func BenchmarkSwarmTasks_128(b *testing.B) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	tasks := make([]protocol.SwarmTaskState, 128)
	states := []string{protocol.SwarmStateRunning, protocol.SwarmStateWaiting, protocol.SwarmStateDone}
	for i := range tasks {
		tasks[i] = protocol.SwarmTaskState{
			TaskID:    fmt.Sprintf("task-%03d", i),
			Title:     fmt.Sprintf("Task %d", i),
			State:     states[i%3],
			Priority:  (i * 17) % 50,
			NotBefore: &now,
		}
	}
	sw := protocol.SwarmInfo{ID: "sw-1", Tasks: tasks}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := SwarmTasks(sw)
		if len(got) != len(tasks) {
			b.Fatalf("len=%d", len(got))
		}
	}
}
