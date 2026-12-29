//go:build !js

package review

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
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

func TestReviewFilesStayInTheRepository(t *testing.T) {
	for _, inside := range []bool{true, false} {
		dir := projectWithLink(t, "kaji.yaml", "review: private words\n", inside)
		_, err := LoadRepoConfig(dir)
		if err == nil || strings.Contains(fmt.Sprint(err), "private") != inside {
			t.Errorf("inside %v: LoadRepoConfig = %v", inside, err)
		}
	}
	// The folder of the checks may be a link too.
	for _, inside := range []bool{true, false} {
		file := projectWithLink(t, "unused", "", inside)
		folder, err := filepath.EvalSymlinks(filepath.Join(file, "unused"))
		if err != nil {
			t.Fatal(err)
		}
		folder = filepath.Dir(folder)
		if err := os.WriteFile(filepath.Join(folder, "private.md"), []byte("private words"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(file, ".kaji"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(folder, filepath.Join(file, ".kaji", "checks")); err != nil {
			t.Fatal(err)
		}
		checks, err := LoadChecks(file, RepoConfig{})
		found := slices.ContainsFunc(checks, func(c protocol.ReviewCheck) bool { return c.Name == "private" })
		if found != inside || (err == nil) != inside || strings.Contains(fmt.Sprint(err), "private") {
			t.Errorf("inside %v: LoadChecks = %+v, %v", inside, checks, err)
		}
	}
}
