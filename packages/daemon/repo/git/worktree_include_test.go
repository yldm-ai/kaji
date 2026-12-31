//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestApplyWorktreeIncludeUsesGitignoreSyntax(t *testing.T) {
	repo := t.TempDir()
	mustGit(t, repo, "init", "--quiet", "-b", "main")
	writeFile(t, filepath.Join(repo, ".gitignore"), ".env*\nbuild/\nsecrets/\n")
	writeFile(t, filepath.Join(repo, ".worktreeinclude"), "# env files anywhere, but not the example\n**/.env*\n!.env.example\n/secrets/\n")
	for _, rel := range []string{".env", ".env.example", "apps/web/.env.local", "secrets/key.pem", "apps/secrets/other.pem", "build/out.bin", "notes.txt"} {
		writeFile(t, filepath.Join(repo, filepath.FromSlash(rel)), rel+"\n")
	}
	wt := t.TempDir()
	copied, err := NewService().ApplyWorktreeInclude(context.Background(), repo, wt)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(copied)
	want := []string{".env", "apps/web/.env.local", "secrets/key.pem"}
	if !slices.Equal(copied, want) {
		t.Fatalf("copied %v, want %v", copied, want)
	}
	if b, err := os.ReadFile(filepath.Join(wt, "apps", "web", ".env.local")); err != nil || string(b) != "apps/web/.env.local\n" {
		t.Fatalf("nested file not copied: %v %q", err, b)
	}
}

func TestApplyWorktreeIncludeWithoutFile(t *testing.T) {
	repo := t.TempDir()
	mustGit(t, repo, "init", "--quiet", "-b", "main")
	writeFile(t, filepath.Join(repo, ".gitignore"), ".env\n")
	writeFile(t, filepath.Join(repo, ".env"), "A=1\n")
	copied, err := NewService().ApplyWorktreeInclude(context.Background(), repo, t.TempDir())
	if err != nil || len(copied) != 0 {
		t.Fatalf("copied %v, %v", copied, err)
	}
}

func TestApplyWorktreeIncludeNamesWhatItCouldNotCopy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	repo := t.TempDir()
	mustGit(t, repo, "init", "--quiet", "-b", "main")
	writeFile(t, filepath.Join(repo, ".gitignore"), ".env*\n")
	writeFile(t, filepath.Join(repo, ".worktreeinclude"), ".env*\n")
	writeFile(t, filepath.Join(repo, ".env"), "A=1\n")
	writeFile(t, filepath.Join(repo, ".env.local"), "B=1\n")
	if err := os.Chmod(filepath.Join(repo, ".env.local"), 0); err != nil {
		t.Fatal(err)
	}
	copied, err := NewService().ApplyWorktreeInclude(context.Background(), repo, t.TempDir())
	if !slices.Equal(copied, []string{".env"}) {
		t.Errorf("copied %v", copied)
	}
	if err == nil || !strings.Contains(err.Error(), ".env.local") {
		t.Errorf("a file was left out and the error is %v", err)
	}
}
