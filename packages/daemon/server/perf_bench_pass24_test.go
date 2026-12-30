//go:build !js

package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchDiffResponse(numFiles int, contentSize int) protocol.CheckoutDiffResponse {
	files := make([]protocol.CheckoutDiffFile, numFiles)
	body := strings.Repeat("func processRequest(ctx context.Context, id string) error { return nil }\n", contentSize/73+1)
	patch := strings.Repeat("@@ -1,4 +1,5 @@\n-old line\n+new line\n context line\n", 40)
	for i := range numFiles {
		files[i] = protocol.CheckoutDiffFile{
			Path:       fmt.Sprintf("packages/daemon/pkg%02d/file_%02d.go", i%5, i),
			Status:     "modified",
			Staged:     i%2 == 0,
			Additions:  20 + i,
			Deletions:  10 + i,
			OldContent: body[:contentSize],
			NewContent: body[:contentSize],
			Patch:      patch,
		}
	}
	return protocol.CheckoutDiffResponse{
		Cwd:   "/workspace/project",
		Mode:  protocol.DiffModeWorkingTree,
		Files: files,
	}
}

func BenchmarkPass24DiffSignature_1MB(b *testing.B) {
	resp := makeBenchDiffResponse(20, 24*1024)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		sum := diffSignature(resp)
		if sum == ([32]byte{}) {
			b.Fatal("zero signature")
		}
	}
}

func TestPass24DiffSignatureSensitivity(t *testing.T) {
	base := makeBenchDiffResponse(3, 128)
	baseSig := diffSignature(base)
	if baseSig != diffSignature(base) {
		t.Fatal("diffSignature not deterministic")
	}

	mutate := func(name string, fn func(*protocol.CheckoutDiffResponse)) {
		t.Helper()
		cp := makeBenchDiffResponse(3, 128)
		fn(&cp)
		if diffSignature(cp) == baseSig {
			t.Fatalf("mutation %s did not change diffSignature", name)
		}
	}

	mutate("cwd", func(r *protocol.CheckoutDiffResponse) { r.Cwd = "/other" })
	mutate("mode", func(r *protocol.CheckoutDiffResponse) { r.Mode = protocol.DiffModeBranchBase })
	mutate("truncated", func(r *protocol.CheckoutDiffResponse) { r.Truncated = true })
	mutate("problem", func(r *protocol.CheckoutDiffResponse) { r.Problem = "warn" })
	mutate("file.path", func(r *protocol.CheckoutDiffResponse) { r.Files[0].Path += "x" })
	mutate("file.staged", func(r *protocol.CheckoutDiffResponse) { r.Files[0].Staged = !r.Files[0].Staged })
	mutate("file.additions", func(r *protocol.CheckoutDiffResponse) { r.Files[0].Additions++ })
	mutate("file.patch", func(r *protocol.CheckoutDiffResponse) { r.Files[0].Patch += "\n" })
	mutate("file.generated", func(r *protocol.CheckoutDiffResponse) { r.Files[0].Generated = true })
	mutate("file.deferred", func(r *protocol.CheckoutDiffResponse) { r.Files[0].Deferred = true })
	mutate("file.oldBlob", func(r *protocol.CheckoutDiffResponse) { r.Files[0].OldBlob = "abc123" })
	mutate("error", func(r *protocol.CheckoutDiffResponse) {
		r.Error = &protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, Message: "conflict", ConflictFiles: []string{"a.go"}}
	})
}
