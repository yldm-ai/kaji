//go:build !js

package gitcmd

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass17DiffWriteParity(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Status: "modified", Path: "apps/cli/main.go", Additions: 12, Deletions: 4, Staged: true, Patch: "@@ -1,2 +1,2 @@\n-old\n+new\n"},
		{Status: "renamed", OldPath: "a.go", Path: "b.go", Additions: 1, Deletions: 1, Patch: "@@ -1 +1 @@\n-a\n+b"},
		{Status: "added", Path: "img.png", Binary: true},
		{Status: "modified", Path: "gen.go", Generated: true, GeneratedReason: "protobuf", Deferred: true},
		{Status: "untracked", Path: "notes.txt", NewContent: "first line\nsecond line\n"},
		{Status: "modified", Path: "huge.bin", TooLarge: true},
	}

	var refFiles bytes.Buffer
	for _, f := range files {
		path := f.Path
		if f.OldPath != "" && f.OldPath != f.Path {
			path = f.OldPath + " -> " + f.Path
		}
		note := diffFileNote(f)
		if f.Staged {
			note = " (staged)" + note
		}
		fmt.Fprintf(&refFiles, "%-10s +%-5d -%-5d %s%s\n", f.Status, f.Additions, f.Deletions, path, note)
	}
	fmt.Fprintln(&refFiles, "(diff size cap reached; later files list stats only)")

	var gotFiles bytes.Buffer
	writeDiffFiles(&gotFiles, files, true)
	if gotFiles.String() != refFiles.String() {
		t.Fatalf("writeDiffFiles mismatch:\ngot:\n%s\nwant:\n%s", gotFiles.String(), refFiles.String())
	}

	var refPatches bytes.Buffer
	for _, f := range files {
		switch {
		case f.Patch != "":
			fmt.Fprint(&refPatches, f.Patch)
			if !strings.HasSuffix(f.Patch, "\n") {
				fmt.Fprintln(&refPatches)
			}
		case f.Status == "untracked" && f.NewContent != "":
			fmt.Fprintf(&refPatches, "untracked file %s\n", f.Path)
			for _, line := range strings.Split(strings.TrimSuffix(f.NewContent, "\n"), "\n") {
				fmt.Fprintln(&refPatches, "+"+line)
			}
		default:
			fmt.Fprintf(&refPatches, "%s file %s%s\n", f.Status, f.Path, diffFileNote(f))
		}
	}

	var gotPatches bytes.Buffer
	writeDiffPatches(&gotPatches, files)
	if gotPatches.String() != refPatches.String() {
		t.Fatalf("writeDiffPatches mismatch:\ngot:\n%s\nwant:\n%s", gotPatches.String(), refPatches.String())
	}
}

func BenchmarkWriteDiffFiles(b *testing.B) {
	files := make([]protocol.CheckoutDiffFile, 200)
	for i := range files {
		files[i] = protocol.CheckoutDiffFile{
			Status:    "modified",
			Path:      fmt.Sprintf("apps/cli/internal/pkg%d/file_%d.go", i%10, i),
			Additions: i*3 + 1,
			Deletions: i%7 + 1,
			Staged:    i%4 == 0,
		}
	}
	var buf bytes.Buffer
	buf.Grow(16 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		writeDiffFiles(&buf, files, false)
	}
}

func BenchmarkWriteDiffPatches(b *testing.B) {
	untracked := strings.Repeat("const sampleLine = \"hello world\"\n", 200)
	files := make([]protocol.CheckoutDiffFile, 30)
	for i := range files {
		if i%3 == 0 {
			files[i] = protocol.CheckoutDiffFile{
				Status:     "untracked",
				Path:       fmt.Sprintf("new_%d.go", i),
				NewContent: untracked,
			}
		} else {
			files[i] = protocol.CheckoutDiffFile{
				Status: "modified",
				Path:   fmt.Sprintf("file_%d.go", i),
				Patch:  strings.Repeat("@@ -1,4 +1,4 @@\n context\n-old\n+new\n", 20),
			}
		}
	}
	var buf bytes.Buffer
	buf.Grow(128 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		writeDiffPatches(&buf, files)
	}
}
