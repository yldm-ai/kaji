//go:build !js

package prompts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkLoadRepo_PaseoJSON(b *testing.B) {
	dir := b.TempDir()
	var sb strings.Builder
	sb.WriteString(`{"prompts":[`)
	for i := range 20 {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"name":"prompt-%02d","title":"Prompt %d","description":"Check module %d","body":"Inspect {{target}} on {{branch}}","fields":[{"name":"target","default":"all"}]}`, i, i, i)
	}
	sb.WriteString(`]}`)
	if err := os.WriteFile(filepath.Join(dir, "paseo.json"), []byte(sb.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, src, err := readConfigPrompts(dir)
		if err != nil || src != "paseo.json" || len(list) != 20 {
			b.Fatalf("readConfigPrompts = %d, %q, %v", len(list), src, err)
		}
	}
}

func BenchmarkReadPromptFiles(b *testing.B) {
	dir := b.TempDir()
	promptsDir := filepath.Join(dir, ".kaji", "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		b.Fatal(err)
	}
	body := strings.Repeat("Review the diff carefully and report edge cases.\n", 80)
	for i := range 20 {
		content := fmt.Sprintf("---\ntitle: Prompt %d\ndescription: Run check %d\n---\n%s", i, i, body)
		if err := os.WriteFile(filepath.Join(promptsDir, fmt.Sprintf("check-%02d.md", i)), []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		files, _, err := readPromptFiles(dir)
		if err != nil || len(files) != 20 {
			b.Fatalf("readPromptFiles = %d, %v", len(files), err)
		}
	}
}
