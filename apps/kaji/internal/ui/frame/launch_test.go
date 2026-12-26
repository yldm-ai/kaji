//go:build !js

package frame

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLaunchProjectPaths(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	got := LaunchProjectPaths([]string{"-psn_0_123", dir, "--open-project", file, missing, "--verbose"})
	if want := []string{dir, file}; !reflect.DeepEqual(got, want) {
		t.Fatalf("LaunchProjectPaths = %v, want %v", got, want)
	}
}
