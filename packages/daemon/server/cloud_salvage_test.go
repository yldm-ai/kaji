//go:build !js

package server

import (
	"archive/tar"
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
	zr, err := gzip.NewReader(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{} // by the end of the name, without the number in front
	bundle := filepath.Join(t.TempDir(), "work.bundle")
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		_, name, _ := strings.Cut(h.Name, "-")
		if files[name] = string(data); strings.HasSuffix(name, ".bundle") {
			write(bundle, string(data))
		}
		if h.Name == "README.txt" && !strings.Contains(string(data), "git fetch") {
			t.Errorf("README = %s", data)
		}
	}
	for name, want := range map[string]string{"plain/0/sub/notes.txt": "from a folder", "nested/0/a.txt": "beside LFS", "nested/0/.git/lfs/objects/large": "from LFS"} {
		if files[name] != want {
			t.Errorf("%s = %q, want %q", name, files[name], want)
		}
	}
	gitT(t, there.repo, "fetch", "--quiet", bundle, "refs/*:refs/salvaged/*")
	gitT(t, there.repo, "cat-file", "-e", "refs/salvaged/kaji/salvage/0/files:new.txt")
}
