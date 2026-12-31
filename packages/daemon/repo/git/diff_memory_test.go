//go:build !js

package git

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A dump that nobody ignored, a video and a large file with one changed line lie in the checkout. A diff shows the contents of none, so it must not take the memory for them either.
func TestADiffKeepsLargeFilesOutOfMemory(t *testing.T) {
	r := newRemoteRepo(t)
	const size = 32 << 20
	line := strings.Repeat("x", 1023) + "\n"
	large := strings.Repeat(line, size/len(line))
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("tracked.sql", large)
	for _, args := range [][]string{{"add", "."}, {"commit", "-qm", "a large file"}} {
		if _, err := runGit(r.ctx, r.dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	write("tracked.sql", large+"one more line\n")
	write("untracked.sql", large)
	write("video.mp4", "\x00")
	if err := os.Truncate(filepath.Join(r.dir, "video.mp4"), size); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, name := range []string{"tracked.sql", "untracked.sql"} {
		out, err := runGit(r.ctx, r.dir, "hash-object", "--no-filters", name)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = strings.TrimSpace(out)
	}
	for _, opts := range []DiffOptions{{Mode: protocol.DiffModeWorkingTree}, {Mode: protocol.DiffModeAll}, {Mode: protocol.DiffModeWorkingTree, StatOnly: true}} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		diff, err := r.svc.DiffWithOptions(r.ctx, r.dir, opts)
		runtime.ReadMemStats(&after)
		if err != nil || len(diff.Files) != 3 {
			t.Fatalf("%+v: %d files, %v", opts, len(diff.Files), err)
		}
		if took := after.TotalAlloc - before.TotalAlloc; took > size/2 {
			t.Errorf("%+v took %s for files of %s", opts, protocol.FormatBytes(took), protocol.FormatBytes(size))
		}
		for _, f := range diff.Files {
			if f.NewContent != "" {
				t.Errorf("%+v: %s has its content", opts, f.Path)
			}
			if opts.StatOnly {
				continue
			}
			if want := ids[f.Path]; f.NewBlob != want || f.TooLarge != (want != "") || f.Binary != (want == "") {
				t.Errorf("%+v: %s has blob %q, too large = %v, binary = %v; its blob is %q", opts, f.Path, f.NewBlob, f.TooLarge, f.Binary, want)
			}
		}
	}
}
