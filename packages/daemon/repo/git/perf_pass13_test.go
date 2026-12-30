//go:build !js

package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass13PackedRefsCacheAndInvalidation(t *testing.T) {
	dir := t.TempDir()
	packedPath := filepath.Join(dir, "packed-refs")
	oid1 := strings.Repeat("a", 40)
	oid2 := strings.Repeat("b", 40)
	if err := os.WriteFile(packedPath, []byte("# pack-refs with: peeled\n"+oid1+" refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, found, ok := readPackedRefCached(packedPath, "refs/heads/main")
	if !ok || !found || got != oid1 {
		t.Fatalf("first read = (%q, %v, %v), want (%q, true, true)", got, found, ok, oid1)
	}
	if _, found, ok := readPackedRefCached(packedPath, "refs/heads/missing"); !ok || found {
		t.Fatalf("missing ref = (%v, %v), want (false, true)", found, ok)
	}
	// Rewrite with a new OID and advance mtime to verify invalidation.
	if err := os.WriteFile(packedPath, []byte("# pack-refs\n"+oid2+" refs/heads/main\n"+oid1+" refs/heads/dev\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(packedPath, future, future)
	got, found, ok = readPackedRefCached(packedPath, "refs/heads/main")
	if !ok || !found || got != oid2 {
		t.Fatalf("updated read = (%q, %v, %v), want (%q, true, true)", got, found, ok, oid2)
	}
}

func TestPass13DirectRemoteOriginURLAndOverrides(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("remote", "add", "origin", "https://example.com/org/repo.git")

	svc := NewService()
	ctx := context.Background()
	if got := svc.RemoteURL(ctx, repo); got != "https://example.com/org/repo.git" {
		t.Fatalf("RemoteURL = %q, want https://example.com/org/repo.git", got)
	}

	// GIT_CONFIG_COUNT override must bypass the direct INI fast path and let git apply insteadOf.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.https://mirror.example.com/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://example.com/")
	if got := svc.RemoteURL(ctx, repo); got != "https://mirror.example.com/org/repo.git" {
		t.Fatalf("RemoteURL with insteadOf = %q, want https://mirror.example.com/org/repo.git", got)
	}
}

func TestPass13CompleteThreadsFastPathAndSortTimeline(t *testing.T) {
	body := []byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"id":"t1","comments":{"pageInfo":{"hasNextPage":false,"endCursor":"c1"},"nodes":[{"id":"m1"}]}}]}}}}}`)
	called := false
	out, err := completeThreads(body, func(args ...string) ([]byte, error) {
		called = true
		return nil, nil
	})
	if err != nil {
		t.Fatalf("completeThreads fast path err: %v", err)
	}
	if called {
		t.Fatal("completeThreads unexpectedly queried when hasNextPage is false")
	}
	if string(out) != string(body) {
		t.Fatalf("fast path modified body")
	}

	t0 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	items := []protocol.PRTimelineItem{
		{ID: "c2", Kind: "review_comment", CreatedAt: t0.Add(time.Minute)},
		{ID: "c1", Kind: "review_comment", CreatedAt: t0},
		{ID: "r1", Kind: "review", CreatedAt: t0},
	}
	sortTimeline(items)
	if items[0].ID != "r1" || items[1].ID != "c1" || items[2].ID != "c2" {
		t.Fatalf("sortTimeline order = [%s, %s, %s], want [r1, c1, c2]", items[0].ID, items[1].ID, items[2].ID)
	}
}

func TestPass13TailLogLinesParity(t *testing.T) {
	log := "l1\nl2\nl3\nl4\nl5\n"
	out, trunc := tailLogLines(log, 3)
	if !trunc || out != "l3\nl4\nl5" {
		t.Fatalf("tailLogLines(3) = (%q, %v), want (l3\\nl4\\nl5, true)", out, trunc)
	}
	out2, trunc2 := tailLogLines(log, 10)
	if trunc2 || out2 != "l1\nl2\nl3\nl4\nl5" {
		t.Fatalf("tailLogLines(10) = (%q, %v)", out2, trunc2)
	}
}

// The user's own settings can rewrite addresses (url.<base>.insteadOf), and git connects to the address that comes out.
func TestRemoteURLFollowsTheSettingsOfTheUser(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, name := range []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"remote", "add", "origin", "gh:org/repo"},
		{"config", "--global", "url.https://github.com/.insteadOf", "gh:"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if got := NewService().RemoteURL(context.Background(), repo); got != "https://github.com/org/repo" {
		t.Fatalf("RemoteURL = %q, want the address git uses", got)
	}
}
