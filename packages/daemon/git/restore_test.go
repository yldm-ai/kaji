//go:build !js

package git

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const beforeRef = "refs/kaji/checkpoints/a1/rewind-1"

// Everything that restoring writes over can be brought back: what the user or another session changed since, and files that git was told not to look at.
func TestRestoreKeepingCanBeTakenBack(t *testing.T) {
	r := newTestRepo(t)
	// The user's own ignore file can cover logs.
	r.git("config", "core.excludesFile", filepath.Join(r.root, "none"))
	r.write("notes.log", "log then\n")
	r.write("place/file.txt", "a file then\n")
	r.write("folder", "a file then\n")
	r.write("settings.txt", "committed\n")
	r.commitAll("then")
	r.git("update-index", "--assume-unchanged", "settings.txt")
	sha, err := PinCheckpoint(r.ctx, r.dir, "refs/kaji/checkpoints/a1/t1/start")
	if err != nil {
		t.Fatal(err)
	}
	r.git("rm", "-q", "--cached", "notes.log", "folder", "place/file.txt")
	for _, name := range []string{"folder", "place"} {
		if err := os.RemoveAll(filepath.Join(r.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	now := map[string]string{
		".gitignore":   "*.log\nplace\n",
		"app.txt":      "by the user\n",
		"notes.log":    "log now\n",
		"place":        "a file in the way\n",
		"folder/a.txt": "in the folder\n",
		"folder/b.log": "ignored in the folder\n",
		"settings.txt": "my own settings\n",
		"binary.bin":   "\x00\x01\r\n\xff",
	}
	for name, text := range now {
		r.write(name, text)
	}

	before, err := RestoreKeeping(r.ctx, r.dir, sha, beforeRef)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"notes.log": "log then\n", "place/file.txt": "a file then\n", "folder": "a file then\n", "binary.bin": now["binary.bin"]} {
		if got := r.read(name); got != text {
			t.Errorf("%s = %q after going back, want %q", name, got, text)
		}
	}
	if got := r.read("settings.txt"); got != "committed\n" {
		t.Errorf("settings.txt = %q after going back", got)
	}

	if _, err := RestoreKeeping(r.ctx, r.dir, before, "refs/kaji/checkpoints/a1/rewind-2"); err != nil {
		t.Fatal(err)
	}
	for name, text := range now {
		if got := r.read(name); got != text {
			t.Errorf("%s = %q after taking it back, want %q", name, got, text)
		}
	}
}

// The checkpoint knows what a file looked like that the user marked as unchanged, so going back does not put the committed one in its place.
func TestCheckpointHoldsFilesMarkedUnchanged(t *testing.T) {
	r := newTestRepo(t)
	r.git("update-index", "--assume-unchanged", "app.txt")
	r.write("app.txt", "my own settings\n")
	sha, err := PinCheckpoint(r.ctx, r.dir, "refs/kaji/checkpoints/a1/t1/start")
	if err != nil {
		t.Fatal(err)
	}
	if err := RestoreSnapshot(r.ctx, r.dir, sha); err != nil {
		t.Fatal(err)
	}
	if got := r.read("app.txt"); got != "my own settings\n" {
		t.Fatalf("app.txt = %q", got)
	}
	if got := r.git("ls-files", "-v", "app.txt"); !strings.HasPrefix(got, "h ") {
		t.Fatalf("the user's mark is gone: %q", got)
	}
}

// A folder with installed packages or a repository of its own stands where a file was, and a restore by git deletes it with everything in it.
func TestRestoreKeepingRefusesToReplaceAFolderItCannotKeep(t *testing.T) {
	for name, fill := range map[string]func(r *testRepo){
		"installed packages": func(r *testRepo) {
			r.write(".gitignore", "node_modules\n")
			for i := range keptIgnoredFiles + 1 {
				r.write("tools/node_modules/"+strconv.Itoa(i), "")
			}
		},
		"a repository": func(r *testRepo) {
			r.write("tools/own/x.js", "installed\n")
			r.git("-C", "tools/own", "init", "-q")
			r.git("-C", "tools/own", "add", ".")
			r.git("-C", "tools/own", "-c", "user.name=Kaji Test", "-c", "user.email=test@kaji.dev", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "own work")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			r.write("tools", "a file then\n")
			sha, err := PinCheckpoint(r.ctx, r.dir, "refs/kaji/checkpoints/a1/t1/start")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(r.dir, "tools")); err != nil {
				t.Fatal(err)
			}
			fill(r)
			r.write("app.txt", "now\n")
			if _, err := RestoreKeeping(r.ctx, r.dir, sha, beforeRef); err == nil || !strings.Contains(err.Error(), "move it away first") {
				t.Fatalf("err = %v", err)
			}
			if got := r.read("app.txt"); got != "now\n" {
				t.Fatalf("a refused rewind wrote app.txt: %q", got)
			}
		})
	}
}

// A file cannot be written half way, as on a full disk. The others are put back too.
func TestRestoreKeepingPutsFilesBackWhenItFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that cannot be written to")
	}
	r := newTestRepo(t)
	r.write("a.txt", "then\n")
	r.write("locked/b.txt", "then\n")
	sha, err := PinCheckpoint(r.ctx, r.dir, "refs/kaji/checkpoints/a1/t1/start")
	if err != nil {
		t.Fatal(err)
	}
	r.write("a.txt", "now\n")
	if err := os.Remove(filepath.Join(r.dir, "locked", "b.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(r.dir, "locked"), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(r.dir, "locked"), 0o700)
	if _, err := RestoreKeeping(r.ctx, r.dir, sha, beforeRef); err == nil || !strings.Contains(err.Error(), "the files are as they were") {
		t.Fatalf("err = %v", err)
	}
	if got := r.read("a.txt"); got != "now\n" {
		t.Fatalf("a.txt = %q", got)
	}
}
