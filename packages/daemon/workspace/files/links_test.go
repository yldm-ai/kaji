//go:build unix

package files

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func linkTo(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func readBack(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSaveKeepsALinkAndWritesItsTarget edits CLAUDE.md where it links to AGENTS.md, as many repositories have it.
func TestSaveKeepsALinkAndWritesItsTarget(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	defer svc.Close()
	target := filepath.Join(root, "docs", "AGENTS.md")
	writeFile(t, target, "old\n")
	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	linkTo(t, "docs/AGENTS.md", filepath.Join(root, "CLAUDE.md"))

	res := svc.Save(root, "CLAUDE.md", "new\n", svc.Version(root, "CLAUDE.md").Revision)
	if res.Status != protocol.FileSaveWritten {
		t.Fatalf("save = %+v", res)
	}
	if got := readBack(t, target); got != "new\n" {
		t.Errorf("the linked file still says %q", got)
	}
	if link, err := os.Readlink(filepath.Join(root, "CLAUDE.md")); err != nil || link != "docs/AGENTS.md" {
		t.Errorf("CLAUDE.md is no longer the link it was: %q, %v", link, err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode of the linked file = %v, %v", info.Mode(), err)
	}
	for _, dir := range []string{root, filepath.Dir(target)} {
		if left, _ := filepath.Glob(filepath.Join(dir, ".kaji-*")); len(left) > 0 {
			t.Errorf("left behind: %v", left)
		}
	}
}

// TestAPipeIsNoFile opens a named pipe, which would wait for somebody to write into it.
func TestAPipeIsNoFile(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	defer svc.Close()
	pipe := filepath.Join(root, "dir", "pipe")
	writeFile(t, filepath.Join(root, "dir", "a.txt"), "a\n")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, open := range map[string]func() error{
		"Read":      func() error { _, err := svc.Read(root, "dir/pipe"); return err },
		"ReadBytes": func() error { _, err := svc.ReadBytes(root, "dir/pipe"); return err },
		"Duplicate": func() error { _, err := svc.Duplicate(root, "dir"); return err },
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { done <- open() }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("no error")
				}
			case <-time.After(5 * time.Second):
				t.Error("waits for a writer")
				// Let the blocked call go.
				if f, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					_ = f.Close()
				}
				<-done
			}
		})
	}
}

// TestAFolderBehindALinkIsAFolder lists links: one to a folder opens, also in a circle, and one to nothing says so. Searching goes through none of them.
func TestAFolderBehindALinkIsAFolder(t *testing.T) {
	root, shared := t.TempDir(), t.TempDir()
	svc := NewService()
	defer svc.Close()
	writeFile(t, filepath.Join(shared, "lib", "needle.txt"), "needle\n")
	writeFile(t, filepath.Join(root, "src", "main.go"), "package main\n")
	for name, to := range map[string]string{"shared": shared, "file": "src/main.go", "gone": "nowhere", "circle": "circle", "src/up": ".."} {
		linkTo(t, to, filepath.Join(root, filepath.FromSlash(name)))
	}
	list := func(dir string) string {
		t.Helper()
		entries, err := svc.List(root, dir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			name := e.Path
			if e.IsDir {
				name += "/"
			}
			if e.Link != "" {
				name += " " + e.Link
			}
			out = append(out, name)
		}
		return strings.Join(out, ", ")
	}
	for dir, want := range map[string]string{
		"":              "shared/ followed, src/, circle missing, file followed, gone missing",
		"shared":        "shared/lib/",
		"shared/lib":    "shared/lib/needle.txt",
		"src":           "src/up/ followed, src/main.go",
		"src/up/src/up": "src/up/src/up/shared/ followed, src/up/src/up/src/, src/up/src/up/circle missing, src/up/src/up/file followed, src/up/src/up/gone missing",
	} {
		if got := list(dir); got != want {
			t.Errorf("%q lists %s\nwant %s", dir, got, want)
		}
	}
	if found, err := svc.Search(root, "needle", 50); err != nil || len(found) != 0 {
		t.Errorf("the search went behind a link: %+v, %v", found, err)
	}
	if found, err := svc.Search(root, "main.go", 50); err != nil || len(found) != 1 {
		t.Errorf("the search went round in a circle: %+v, %v", found, err)
	}
	if found, err := svc.Search(root, "shared", 50); err != nil || len(found) != 1 || !found[0].IsDir || found[0].Link != protocol.FileLinkFollowed {
		t.Errorf("the search finds the link as %+v, %v", found, err)
	}
	if res, err := svc.ContentSearch(t.Context(), root, protocol.FileContentSearchRequest{Query: "needle"}); err != nil || len(res.Matches) != 0 {
		t.Errorf("the search in files went behind a link: %+v, %v", res.Matches, err)
	}
}
