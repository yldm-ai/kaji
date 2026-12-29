//go:build !js

package metadata

import (
	"os"
	"path/filepath"
	"testing"
)

// projectWithLink makes a repository whose folder app has name as a link to a file with content, which lies in the repository or outside of it, and gives the folder.
func projectWithLink(t *testing.T, name, content string, inside bool) string {
	t.Helper()
	repo := t.TempDir()
	dir, target := filepath.Join(repo, "app"), filepath.Join(repo, "shared", "file")
	if !inside {
		target = filepath.Join(t.TempDir(), "file")
	}
	link := filepath.Join(dir, filepath.FromSlash(name))
	for _, folder := range []string{filepath.Join(repo, ".git"), filepath.Dir(target), filepath.Dir(link)} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	return dir
}

func TestProjectInstructionsStayInTheRepository(t *testing.T) {
	for name, content := range map[string]string{
		"kaji.yaml":  "metadataGeneration:\n  commitMessage:\n    instructions: private words\n",
		"paseo.json": `{"metadataGeneration":{"commitMessage":{"instructions":"private words"}}}`,
	} {
		for _, inside := range []bool{true, false} {
			if got := ReadProjectInstructions(projectWithLink(t, name, content, inside)); (len(got) > 0) != inside {
				t.Errorf("%s, inside %v: instructions = %v", name, inside, got)
			}
		}
	}
}
