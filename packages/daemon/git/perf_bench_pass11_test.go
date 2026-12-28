//go:build !js

package git

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkPass11ReadLooseBlob_64KB(b *testing.B) {
	commonDir := b.TempDir()
	content := bytes.Repeat([]byte("func handler(ctx context.Context) error { return nil }\n"), 1200)
	oid := blobID(content)
	objDir := filepath.Join(commonDir, "objects", oid[:2])
	if err := os.MkdirAll(objDir, 0o755); err != nil {
		b.Fatal(err)
	}
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	_, _ = fmt.Fprintf(zw, "blob %d\x00", len(content))
	_, _ = zw.Write(content)
	if err := zw.Close(); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(objDir, oid[2:]), compressed.Bytes(), 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(content)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		blob, ok := readLooseBlob(commonDir, oid, false)
		if !ok || !blob.found || len(blob.content) != len(content) {
			b.Fatalf("readLooseBlob failed: ok=%v blob=%+v", ok, blob)
		}
	}
}

func BenchmarkPass11SplitUnifiedPatches_100Files(b *testing.B) {
	sample, _, _ := buildRawNumstatPatchSample(100)
	// Extract the patch section and build expected headerToPath map.
	idx := strings.Index(sample, "diff --git ")
	patchOut := sample[idx:]
	headerToPath := make(map[string]string, 200)
	for i := range 100 {
		p := fmt.Sprintf("packages/daemon/mod%d/file_%d.go", i%10, i)
		headerToPath["diff --git a/"+p+" b/"+p] = p
		headerToPath["diff --git "+p+" "+p] = p
	}
	b.SetBytes(int64(len(patchOut)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := splitUnifiedPatches(patchOut, headerToPath)
		if len(got) != 100 {
			b.Fatalf("got %d patches", len(got))
		}
	}
}
