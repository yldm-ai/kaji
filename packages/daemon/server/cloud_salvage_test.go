//go:build !js

package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCloudSalvage packs the unsaved work of a daemon as the owner of a cloud node asks for it.
func TestCloudSalvage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	_, there, _ := newPlacedHosts(t, ctx, 4)
	gitT(t, there.repo, "pull", "--quiet", "origin", "main")
	var packed protocol.CloudSalvage
	if err := there.cl.Call(ctx, protocol.MsgCloudSalvageReq, nil, &packed); err == nil {
		t.Fatal("packed although nothing is unsaved")
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(there.repo, "new.txt"), "from the repository")
	base := filepath.Dir(there.repo)
	plain, nested := filepath.Join(base, "plain"), filepath.Join(base, "nested")
	write(filepath.Join(plain, "sub", "notes.txt"), "from a folder")
	gitT(t, base, "init", "--quiet", nested)
	write(filepath.Join(nested, ".git", "lfs", "objects", "large"), "from LFS")
	write(filepath.Join(nested, "a.txt"), "beside LFS")
	for _, dir := range []string{plain, nested} {
		if _, err := there.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := there.cl.Call(ctx, protocol.MsgCloudSalvageReq, nil, &packed); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		t.Helper()
		var now protocol.CloudSalvage
		if err := there.cl.Call(ctx, protocol.MsgCloudSalvageStateReq, nil, &now); err != nil {
			t.Fatal(err)
		}
		return now.State
	}
	// The answer to an earlier request may still be on its way, and both would write the same files.
	there.salvaging.Lock()
	err := there.cl.Call(ctx, protocol.MsgCloudSalvageReq, nil, nil)
	there.salvaging.Unlock()
	if err == nil || !strings.Contains(err.Error(), "being packed already") {
		t.Errorf("a second packing at the same time: %v", err)
	}
	if now := state(); packed.State == "" || now != packed.State {
		t.Errorf("state = %q, packed %q, although nothing changed", now, packed.State)
	}
	for _, path := range []string{filepath.Join(there.repo, "new.txt"), filepath.Join(plain, "sub", "notes.txt"), filepath.Join(nested, "a.txt")} {
		before := state()
		write(path, "saved again, longer")
		if state() == before {
			t.Errorf("the state is the same after a change of %s", path)
		}
	}
	raw, err := os.ReadFile(packed.Path)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(raw); int64(len(raw)) != packed.Size || hex.EncodeToString(sum[:]) != packed.SHA256 {
		t.Errorf("packed = %+v, the file has %d bytes", packed, len(raw))
	}
	files := salvagedFiles(t, raw)
	if !strings.Contains(files["README.txt"], "git fetch") {
		t.Errorf("README = %s", files["README.txt"])
	}
	bundle := filepath.Join(t.TempDir(), "work.bundle")
	write(bundle, files[filepath.Base(there.repo)+".bundle"])
	for name, want := range map[string]string{"plain/0/sub/notes.txt": "from a folder", "nested/0/a.txt": "beside LFS", "nested/0/.git/lfs/objects/large": "from LFS"} {
		if files[name] != want {
			t.Errorf("%s = %q, want %q", name, files[name], want)
		}
	}
	gitT(t, there.repo, "fetch", "--quiet", bundle, "refs/*:refs/salvaged/*")
	gitT(t, there.repo, "cat-file", "-e", "refs/salvaged/kaji/salvage/0/files:new.txt")
}

// salvagedFiles unpacks an archive of a node. The names are without the number that each place has in front.
func salvagedFiles(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		name := h.Name
		if _, rest, numbered := strings.Cut(name, "-"); numbered {
			name = rest
		}
		files[name] = string(data)
	}
}

// A repository in a folder that Git ignores counts, as it does when a worktree is removed: nothing else says that it is there. The worktrees of a repository that lie in such a folder are its own and are not packed a second time.
func TestCloudSalvageFindsRepositoriesThatGitIgnores(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	_, there, _ := newPlacedHosts(t, ctx, 4)
	gitT(t, there.repo, "pull", "--quiet", "origin", "main")
	if err := os.WriteFile(filepath.Join(there.repo, ".git", "info", "exclude"), []byte("vendor/\n.trees/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, there.repo, "worktree", "add", "--quiet", "--detach", filepath.Join(there.repo, ".trees", "side"))
	unsaved := func() []string {
		t.Helper()
		places, err := there.unsavedPlaces(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range places {
			out = append(out, p.what)
		}
		return out
	}
	lib := filepath.Join(there.repo, "vendor", "deep", "lib")
	gitT(t, there.repo, "init", "--quiet", lib)
	if got := unsaved(); len(got) != 0 {
		t.Fatalf("unsaved = %q although an empty repository has no work", got)
	}
	save := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(lib, "lib.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	save("patched")
	gitT(t, lib, "add", ".")
	gitT(t, lib, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "--quiet", "-m", "patch")
	if got := unsaved(); len(got) != 1 || !strings.HasPrefix(got[0], "commits on no remote in ") || !strings.HasSuffix(got[0], filepath.Join("vendor", "deep", "lib")) {
		t.Fatalf("unsaved = %q", got)
	}
	var packed, now protocol.CloudSalvage
	if err := there.cl.Call(ctx, protocol.MsgCloudSalvageReq, nil, &packed); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(packed.Path)
	if err != nil {
		t.Fatal(err)
	}
	files := salvagedFiles(t, raw)
	if len(files) != 2 || files["lib.bundle"] == "" {
		t.Fatalf("packed %d files: %s", len(files), files["README.txt"])
	}
	bundle, clone := filepath.Join(t.TempDir(), "lib.bundle"), filepath.Join(t.TempDir(), "clone")
	if err := os.WriteFile(bundle, []byte(files["lib.bundle"]), 0o600); err != nil {
		t.Fatal(err)
	}
	gitT(t, there.repo, "init", "--quiet", clone)
	gitT(t, clone, "fetch", "--quiet", bundle, "refs/*:refs/salvaged/*")
	gitT(t, clone, "cat-file", "-e", "refs/salvaged/kaji/salvage/0/head:lib.txt")

	save("patched again")
	if err := there.cl.Call(ctx, protocol.MsgCloudSalvageStateReq, nil, &now); err != nil || now.State == packed.State {
		t.Errorf("the state is the same after a change: %v", err)
	}

	// What nobody can look into may hold a repository too, so the node stays.
	if os.Getuid() == 0 {
		return
	}
	locked := filepath.Join(there.repo, "vendor", "locked")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if err := there.cl.Call(ctx, protocol.MsgCloudSalvageReq, nil, nil); err == nil || !strings.Contains(err.Error(), "could not be searched for repositories") {
		t.Errorf("packed although a folder cannot be read: %v", err)
	}
}
