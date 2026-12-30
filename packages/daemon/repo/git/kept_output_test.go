//go:build !js

package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// heldBy is how much more memory is in use after fill than before, while its result is still held.
func heldBy(t *testing.T, fill func() any) int64 {
	t.Helper()
	inUse := func() int64 {
		var m runtime.MemStats
		// The second round empties the pools too.
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := inUse()
	held := fill()
	after := inUse()
	runtime.KeepAlive(held)
	return after - before
}

func keptRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	mustGit(t, dir, "init", "-q", "-b", "main")
	mustGit(t, dir, "config", "user.email", "test@kaji.dev")
	mustGit(t, dir, "config", "user.name", "Kaji Test")
	writeFile(t, filepath.Join(dir, "app.go"), "package app\n")
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-q", "-m", "initial")
	return dir
}

// A workspace keeps its status for as long as it exists, so the status must not hold the listing of changed files its branch was read from.
func TestKeptStatusHoldsNoListing(t *testing.T) {
	dir := keptRepo(t)
	const files, statuses = 2000, 8
	for i := range files {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%0200d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewService()
	if st := svc.LocalStatus(context.Background(), dir, "main"); st.Untracked != files || st.Branch != "main" || !isHexOID(st.HeadSHA) {
		t.Fatalf("status: %+v", st)
	}
	held := heldBy(t, func() any {
		var kept []protocol.CheckoutStatus
		for range statuses {
			kept = append(kept, svc.LocalStatus(context.Background(), dir, "main"))
		}
		return kept
	})
	t.Logf("%d statuses hold %d KB", statuses, held>>10)
	if held > 512<<10 {
		t.Fatalf("%d statuses hold %d KB, a listing of the files is %d KB", statuses, held>>10, files*206>>10)
	}
}

// The caches of diffs count what a diff shows, so a diff must not hold the changes of a generated file that it leaves out.
func TestKeptDiffHoldsNoOmittedChanges(t *testing.T) {
	dir := keptRepo(t)
	const commits = 6
	var shas []string
	for c := range commits {
		var lock strings.Builder
		for i := range 25000 {
			fmt.Fprintf(&lock, "example.com/module/%d/%d v1.0.0 h1:0000000000000000000=\n", c, i)
		}
		writeFile(t, filepath.Join(dir, "go.sum"), lock.String())
		writeFile(t, filepath.Join(dir, "app.go"), fmt.Sprintf("package app\n\nconst n = %d\n", c))
		mustGit(t, dir, "add", ".")
		mustGit(t, dir, "commit", "-q", "-m", "change")
		shas = append(shas, mustGit(t, dir, "rev-parse", "HEAD"))
	}
	check := func(files []protocol.CheckoutDiffFile) {
		t.Helper()
		if len(files) != 2 || files[0].Path != "app.go" || !strings.Contains(files[0].Patch, "const n") || files[1].Path != "go.sum" || !files[1].Deferred || files[1].Patch != "" {
			t.Fatalf("files: %+v", files)
		}
	}
	for name, read := range map[string]func(*Service, string){
		"commit": func(s *Service, sha string) {
			resp, err := s.CommitDiff(context.Background(), dir, sha, "", "")
			if err != nil {
				t.Fatal(err)
			}
			check(resp.Files)
		},
		"branch": func(s *Service, sha string) {
			resp, err := s.DiffWithOptions(context.Background(), dir, DiffOptions{Mode: protocol.DiffModeBranchBase, BaseRef: sha + "~1"})
			if err != nil {
				t.Fatal(err)
			}
			check(resp.Files)
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc := NewService()
			held := heldBy(t, func() any {
				for _, sha := range shas {
					read(svc, sha)
				}
				return svc
			})
			if n := len(svc.commitDiffs.entries) + len(svc.branchDiffs.entries); n != commits {
				t.Fatalf("%d diffs are kept", n)
			}
			t.Logf("%d diffs hold %d KB", commits, held>>10)
			if held > 512<<10 {
				t.Fatalf("%d diffs hold %d KB", commits, held>>10)
			}
		})
	}
}
