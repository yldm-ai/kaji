//go:build !js

package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseReviewLimit(t *testing.T) {
	n, err := ParseReviewLimit([]byte("acceptance:\n  reviewLimit: 20\n"))
	if err != nil || n != 20 {
		t.Errorf("read %d, %v", n, err)
	}
	if n, err := ParseReviewLimit([]byte("worktree: [")); err != nil || n != 0 {
		t.Errorf("a file without the section: %d, %v", n, err)
	}
	for _, bad := range []string{"acceptance: [", "acceptance:\n  reviewLimit: -1\n", "acceptance:\n  reviewLimit: twenty\n"} {
		if _, err := ParseReviewLimit([]byte(bad)); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	if got := stricterReviewLimit(0, 20); got != 20 {
		t.Errorf("lifted to %d", got)
	}
	if got := stricterReviewLimit(20, 5); got != 5 {
		t.Errorf("combined to %d", got)
	}
}

// The rule of the default branch holds for a branch that has taken it out or raised it.
func TestABranchCannotLiftTheReviewLimit(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "feature/boost")
	git := func(args ...string) {
		t.Helper()
		if _, err := runGit(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(repo, "kaji.yaml")
	if err := os.WriteFile(file, []byte("acceptance:\n  reviewLimit: 20\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "rule")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("rm", "-q", "kaji.yaml")
	git("commit", "-m", "no rule")
	limit, err := NewService().ReviewLimit(t.Context(), repo)
	if err != nil || limit != 20 {
		t.Errorf("removed on branch: limit %d, %v", limit, err)
	}
	if err := os.WriteFile(file, []byte("acceptance:\n  reviewLimit: 50\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if limit, err := NewService().ReviewLimit(t.Context(), repo); err != nil || limit != 20 {
		t.Errorf("raised on branch: limit %d, %v", limit, err)
	}
	if err := os.WriteFile(file, []byte("acceptance:\n  reviewLimit: 10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if limit, err := NewService().ReviewLimit(t.Context(), repo); err != nil || limit != 10 {
		t.Errorf("tightened on branch: limit %d, %v", limit, err)
	}
	if limit, err := NewService().ReviewLimit(t.Context(), t.TempDir()); err != nil || limit != 0 {
		t.Errorf("outside a repository: limit %d, %v", limit, err)
	}
}
