package gitbin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppleGitNeedsTheDeveloperTools(t *testing.T) {
	tools, xcode := t.TempDir(), t.TempDir()
	for _, bin := range []string{filepath.Join(tools, "usr/bin/git"), filepath.Join(xcode, "Contents/Developer/usr/bin/git")} {
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for dir, want := range map[string]bool{"": false, t.TempDir(): false, tools: true, xcode: true} {
		if got := developerGit(dir); got != want {
			t.Errorf("%q: %v", dir, got)
		}
	}
	t.Setenv("DEVELOPER_DIR", tools)
	if developerDir() != tools {
		t.Error("the chosen tools are not used")
	}
}
