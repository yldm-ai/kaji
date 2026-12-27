//go:build !js

package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSharedLinksOfWorktreesMadeTogetherKeepTheExcludeFile(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	ctx := context.Background()
	exclude := filepath.Join(f.main, ".git", "info", "exclude")
	const own = "# the user's own\n/scratch.txt\n"
	for round := range 20 {
		writeFile(t, exclude, own+strings.Repeat("# padding\n", 2000))
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				if err := excludeSharedLink(ctx, f.wt, fmt.Sprintf("cache-%d", i)); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		b, err := os.ReadFile(exclude)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(b), own) {
			t.Fatalf("round %d: the user's lines are gone", round)
		}
		for i := range 8 {
			if n := strings.Count(string(b), fmt.Sprintf("/cache-%d\n", i)); n != 1 {
				t.Fatalf("round %d: /cache-%d is there %d times", round, i, n)
			}
		}
	}
}

func TestSharedLinkWithPatternCharactersIsExcluded(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	const rel = "app/[id]/node_modules"
	writeFile(t, filepath.Join(f.main, "app", "[id]", "node_modules", "x.js"), "1\n")
	writeFile(t, filepath.Join(f.main, "app", "[id]", "page.tsx"), "page\n")
	mustGit(t, f.main, "add", ".")
	mustGit(t, f.main, "commit", "-q", "-m", "page")
	mustGit(t, f.wt, "merge", "-q", "main")
	got := NewService().LinkSharedDirectories(context.Background(), f.main, f.wt, []string{rel})
	if len(got) != 1 || !got[0].Linked {
		t.Fatalf("shared = %+v", got)
	}
	if out := mustGit(t, f.wt, "status", "--porcelain"); out != "" {
		t.Fatalf("the link shows as a change: %s", out)
	}
}
