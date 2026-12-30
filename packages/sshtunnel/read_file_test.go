//go:build !js && !windows

package sshtunnel

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFile(t *testing.T) {
	setupFakeSSH(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "it's $(touch pwned) work.tar.gz")
	// Larger than the output that Run keeps, and binary.
	want := bytes.Repeat([]byte{0, 1, '\n', 0xff}, 1<<20)
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := ReadFile(t.Context(), Target{Host: "dev@box"}, path, &got); err != nil || !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("read %d of %d bytes: %v", got.Len(), len(want), err)
	}
	if err := ReadFile(t.Context(), Target{Host: "dev@box"}, filepath.Join(dir, "missing"), &got); err == nil || !strings.Contains(err.Error(), "No such file") {
		t.Errorf("a missing file: %v", err)
	}
}
