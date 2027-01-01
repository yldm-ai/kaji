//go:build !js

package files

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDeleteRefusesRootAndMissingEntry(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	keep := filepath.Join(root, "dir", "keep.txt")
	writeFile(t, keep, "x")
	for _, rel := range []string{"", ".", "dir/..", "missing.txt"} {
		if err := svc.Delete(root, rel); err == nil {
			t.Errorf("Delete(%q) succeeded", rel)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("a refused delete removed files: %v", err)
	}
	if err := svc.Delete(root, "dir"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(keep)); !os.IsNotExist(err) {
		t.Fatalf("dir after delete: %v", err)
	}
}

func TestRenameNeverReplaces(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	writeFile(t, filepath.Join(root, "a.txt"), "a")
	writeFile(t, filepath.Join(root, "b.txt"), "b")
	for _, pair := range [][2]string{{"a.txt", "b.txt"}, {"missing.txt", "c.txt"}, {"a.txt", "."}, {".", "c"}} {
		if err := svc.Rename(root, pair[0], pair[1]); err == nil {
			t.Errorf("Rename(%q, %q) succeeded", pair[0], pair[1])
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(b) != "b" {
		t.Fatalf("b.txt was replaced with %q", b)
	}
	// A change of case alone is a rename on every file system.
	if err := svc.Rename(root, "a.txt", "A.txt"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 2 || entries[0].Name() != "A.txt" {
		t.Fatalf("entries = %v %v", entries, err)
	}
}

func TestDeleteAndRenameActOnTheLink(t *testing.T) {
	root, shared := t.TempDir(), t.TempDir()
	svc := NewService()
	kept := filepath.Join(shared, "kept.txt")
	writeFile(t, kept, "x")
	link := filepath.Join(root, "node_modules")
	if err := os.Symlink(shared, link); err != nil {
		t.Skip(err)
	}
	if err := svc.Rename(root, "node_modules", "deps"); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(root, "deps")); err != nil || target != shared {
		t.Fatalf("renamed link = %q %v", target, err)
	}
	writeFile(t, filepath.Join(root, "dir", "a.txt"), "a")
	if err := os.Symlink(shared, filepath.Join(root, "dir", "inner")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"deps", "dir"} {
		if err := svc.Delete(root, rel); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Fatalf("%s after delete: %v", rel, err)
		}
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("deleting a link reached what it points to: %v", err)
	}
}

func TestAbsolutePaths(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	inside := filepath.Join(root, "sub", "a.txt")
	if err := svc.WriteBytes(root, inside, []byte("a")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(inside); err != nil || string(b) != "a" {
		t.Fatalf("%s = %q %v", inside, b, err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := svc.Read(root, filepath.Join(real, "sub", "a.txt")); err != nil || res.Content != "a" {
		t.Fatalf("read by the resolved path = %+v %v", res, err)
	}
	outside := filepath.Join(t.TempDir(), "abs.txt")
	if err := svc.WriteBytes(root, outside, []byte("b")); err == nil || !strings.Contains(err.Error(), "outside the workspace") {
		t.Fatalf("absolute path outside: %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 {
		t.Fatalf("a refused write left %v", entries)
	}
}

func TestSuggestDirectoriesLimit(t *testing.T) {
	root := t.TempDir()
	for i := range 60 {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("d%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for limit, want := range map[int]int{0: 20, 30: 30, 60: 50} {
		if got := len(NewService().SuggestDirectories(root, "d", limit)); got != want {
			t.Errorf("limit %d gave %d folders, want %d", limit, got, want)
		}
	}
}

// The limit of a walk counts entries, not folders: a project of many small folders is far below it.
func TestSearchReadsAProjectOfManySmallFolders(t *testing.T) {
	root := t.TempDir()
	const folders = searchMaxVisited / 25
	for i := range folders {
		dir := filepath.Join(root, "src", "group"+strconv.Itoa(i%40), "part"+strconv.Itoa(i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.ts"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	buckets, _, _, capped, err := collectWorkspaceEntriesStamped(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, entries := range buckets {
		for _, e := range entries {
			if e.name == "index.ts" {
				found++
			}
		}
	}
	if capped || found != folders {
		t.Fatalf("the walk found %d of %d files, stopped early: %v", found, folders, capped)
	}
}

func TestDuplicateCopiesAFolderThatNobodyMayWriteTo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such folders")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "module", "locked")
	writeFile(t, filepath.Join(locked, "file.go"), "package locked\n")
	for _, dir := range []string{locked, filepath.Dir(locked)} {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	// The clean-up of the test must be able to remove them.
	defer func() {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				return os.Chmod(path, 0o755)
			}
			return nil
		})
	}()
	made, err := NewService().Duplicate(root, "module")
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(root, made, "locked")
	if b, err := os.ReadFile(filepath.Join(copied, "file.go")); err != nil || string(b) != "package locked\n" {
		t.Fatalf("the copy has %q, %v", b, err)
	}
	for _, dir := range []string{copied, filepath.Dir(copied)} {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o555 {
			t.Fatalf("%s: %v, %v; want the mode of the original", dir, info.Mode(), err)
		}
	}
}

// The command center shows the best of the files it gets, so the one named like the query must be among them, however many others lie below a folder of that name.
func TestSuggestionsHaveTheFileNamedLikeTheQuery(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "project")
	for i := range 60 {
		writeFile(t, filepath.Join(root, "api", "server", fmt.Sprintf("part%02d.go", i)), "package server\n")
	}
	writeFile(t, filepath.Join(root, "web", "http_server.go"), "package web\n")
	writeFile(t, filepath.Join(root, "web", "server.go"), "package web\n")
	got := NewService().SuggestDirectories(root, "server", 50)
	if len(got) != 50 || got[0].Path != "api/server" || got[1].Path != "web/server.go" || got[2].Path != "web/http_server.go" || got[3].Path != "api/server/part00.go" {
		t.Errorf("%d suggestions, first %+v; want the names first", len(got), got[:min(4, len(got))])
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip(err)
	}
	if got := NewService().SuggestDirectories(link, "http_server", 50); len(got) != 1 || got[0].Path != "web/http_server.go" {
		t.Errorf("suggestions in a project opened by a link = %+v", got)
	}
}

// Somebody who asks for .env by its name means the file that Git ignores. What lies in an ignored folder stays out, and so does most of what a build leaves beside its sources.
func TestSuggestionsHaveFilesThatGitIgnores(t *testing.T) {
	root := commitFiles(t, ".env.example", "web/app.go", "main.env/readme.md", "src/main.go", "src/domain.go")
	writeFile(t, filepath.Join(root, ".gitignore"), ".env\nnode_modules\ngenerated/\n*.o\n")
	for _, name := range []string{".env", "web/.env", "generated/.env", "node_modules/pkg/.env"} {
		writeFile(t, filepath.Join(root, name), "KEY=1\n")
	}
	for i := range 200 {
		writeFile(t, filepath.Join(root, "src", fmt.Sprintf("main%03d.o", i)), "")
	}
	svc := NewService()
	find := func(query string) []string {
		var paths []string
		for _, one := range svc.SuggestDirectories(root, query, 50) {
			paths = append(paths, one.Path)
		}
		return paths
	}
	if got, want := find(".env"), []string{".env.example", "main.env", ".env", "web/.env", "main.env/readme.md"}; !slices.Equal(got, want) {
		t.Errorf("suggestions for .env = %q, want %q", got, want)
	}
	got := find("main")
	if len(got) != 4+maxIgnoredSuggestions || !slices.Equal(got[:4], []string{"main.env", "src/main.go", "src/domain.go", "src/main000.o"}) || got[len(got)-1] != "main.env/readme.md" {
		t.Errorf("suggestions for main = %q", got)
	}
	// The search and what goes through the contents of files leave them out as before.
	if found, err := svc.Search(root, ".env", 50); err != nil || slices.ContainsFunc(found, func(e protocol.FileEntry) bool { return e.Name == ".env" }) {
		t.Errorf("the search finds %+v, %v", found, err)
	}
	if found, err := svc.ContentSearch(t.Context(), root, protocol.FileContentSearchRequest{Query: "KEY=1"}); err != nil || len(found.Matches) != 0 {
		t.Errorf("the search in files finds %+v, %v", found.Matches, err)
	}
	// One that is made later is there at once, and one that Git no longer ignores is there once.
	writeFile(t, filepath.Join(root, "src", ".env"), "KEY=1\n")
	if got := find("src/.env"); !slices.Equal(got, []string{"src/.env"}) {
		t.Errorf("suggestions for a new file = %q", got)
	}
	writeFile(t, filepath.Join(root, ".gitignore"), "node_modules\ngenerated/\n*.o\n")
	if got := find("web/.env"); !slices.Equal(got, []string{"web/.env"}) {
		t.Errorf("suggestions for a file that is not ignored any more = %q", got)
	}
}

// A folder without write permission that was copied before the failure must not keep the unfinished copy there.
func TestDuplicateThatFailsLeavesNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such folders")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may read every file")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "module", "a")
	writeFile(t, filepath.Join(locked, "file.go"), "package a\n")
	writeFile(t, filepath.Join(root, "module", "b"), "secret\n")
	if err := os.Chmod(filepath.Join(root, "module", "b"), 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	// The clean-up of the test must be able to remove them.
	defer func() {
		for _, dir := range []string{locked, filepath.Join(root, "module copy", "a")} {
			_ = os.Chmod(dir, 0o755)
		}
	}()
	if made, err := NewService().Duplicate(root, "module"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("Duplicate = %q, %v; want that a file cannot be read", made, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "module copy")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the unfinished copy is still there: %v", err)
	}
	if info, err := os.Stat(locked); err != nil || info.Mode().Perm() != 0o555 {
		t.Errorf("the original has the mode %v, %v", info.Mode(), err)
	}
}
