//go:build !js

package scripts

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkScripts_PackageScripts(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"name":"bench-app","version":"1.0.0","scripts":{"dev":"vite","build":"vite build","test":"vitest run","lint":"eslint .","prebuild":"rm -rf dist","postinstall":"husky install"`)
	for i := range 35 {
		fmt.Fprintf(&sb, `,"task:%02d":"node scripts/task-%02d.mjs"`, i, i)
	}
	sb.WriteString(`}}`)
	manifest := []byte(sb.String())

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := packageScripts(manifest)
		if len(got) == 0 {
			b.Fatal("empty scripts")
		}
	}
}

func BenchmarkScripts_MakeTargets(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(".PHONY: all build test lint clean fmt vet\n\n")
	for i := range 40 {
		fmt.Fprintf(&sb, "target-%02d: dep-%02d\n\t@echo running target %d\n\t@go test ./pkg%02d\n\n", i, i, i, i)
	}
	makefile := []byte(sb.String())

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := makeTargets(makefile)
		if len(got) == 0 {
			b.Fatal("empty targets")
		}
	}
}
