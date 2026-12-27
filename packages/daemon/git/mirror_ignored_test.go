//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// mirrorTest applies the working state of src to dst as a mirror does.
type mirrorTest struct {
	t            *testing.T
	svc          *Service
	src, dst     string
	branch, head string
	applied      string
}

// newMirrorTest has repositories with the given rules as their .gitignore. The rules of the person who runs the test do not count.
func newMirrorTest(t *testing.T, rules string) *mirrorTest {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, src, dst := moveRepos(t)
	m := &mirrorTest{t: t, svc: NewService(), src: src, dst: dst}
	m.commit(".gitignore", rules)
	mustGit(t, src, "push", "--quiet", "origin", "HEAD")
	mustGit(t, dst, "pull", "--quiet", "--ff-only")
	m.branch, m.head = mustGit(t, dst, "branch", "--show-current"), mustGit(t, dst, "rev-parse", "HEAD")
	return m
}

func (m *mirrorTest) apply() error {
	m.t.Helper()
	opts := defaultMoveOptions(m.t)
	snap, err := m.svc.BuildMoveSnapshot(context.Background(), m.src, opts)
	if err != nil || len(snap.Blockers) > 0 {
		m.t.Fatalf("snapshot: %+v, %v", snap.Blockers, err)
	}
	_, _, err = m.svc.ApplyMirror(context.Background(), m.dst, snap.Git, m.applied, partFile(opts.Dir, snap.Parts, protocol.SessionMovePartBundle), partFile(opts.Dir, snap.Parts, protocol.SessionMovePartPatch), partFile(opts.Dir, snap.Parts, protocol.SessionMovePartUntracked))
	if err == nil {
		m.applied = snap.Git.HeadSHA
	}
	return err
}

func (m *mirrorTest) mustApply() {
	m.t.Helper()
	if err := m.apply(); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mirrorTest) write(dir, name, body string) {
	m.t.Helper()
	writeFile(m.t, filepath.Join(dir, filepath.FromSlash(name)), body)
}

func (m *mirrorTest) commit(name, body string) {
	m.t.Helper()
	m.write(m.src, name, body)
	mustGit(m.t, m.src, "add", "--force", "--", name)
	mustGit(m.t, m.src, "commit", "--quiet", "-m", "change "+name)
}

// has checks the content of name in the target; "" stands for no file.
func (m *mirrorTest) has(step, name, want string) {
	m.t.Helper()
	if b, err := os.ReadFile(filepath.Join(m.dst, filepath.FromSlash(name))); string(b) != want || (want == "") != os.IsNotExist(err) {
		m.t.Fatalf("%s: %s = %q, %v; want %q", step, name, b, err, want)
	}
}

const own = "the user's own\n"

// The rule for the user's file is in an uncommitted .gitignore of the mirrored workspace.
func TestMirrorKeepsFilesOnlyTheMirroredRulesIgnore(t *testing.T) {
	m := newMirrorTest(t, "*.log\n")
	m.write(m.src, ".gitignore", "*.log\nmine.txt\n")
	m.write(m.src, "notes/mirrored.txt", "from the source\n")
	m.mustApply()
	m.write(m.dst, "mine.txt", own)

	mustGit(t, m.src, "checkout", "--", ".gitignore")
	if err := os.RemoveAll(filepath.Join(m.src, "notes")); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"first apply without the rule", "second apply without the rule"} {
		m.mustApply()
		m.has(step, "mine.txt", own)
		m.has(step, "notes/mirrored.txt", "")
	}
	if _, err := os.Stat(filepath.Join(m.dst, "notes")); !os.IsNotExist(err) {
		t.Fatalf("the folder of the mirrored file is still there: %v", err)
	}
	if err := m.svc.RestoreMirrorTarget(context.Background(), m.dst, m.branch, m.head); err != nil {
		t.Fatal(err)
	}
	m.has("restore", "mine.txt", own)
}

func TestMirrorKeepsAFileTheSourceStopsIgnoring(t *testing.T) {
	m := newMirrorTest(t, "mine.txt\n")
	m.write(m.dst, "mine.txt", own)
	m.write(m.src, "mirrored.txt", "from the source\n")
	m.mustApply()
	m.commit(".gitignore", "*.log\n")
	m.write(m.src, "app.go", "package app // one\n")
	m.mustApply()
	m.has("rule dropped", "mine.txt", own)

	// The mirror goes on following its source.
	if err := os.Remove(filepath.Join(m.src, "mirrored.txt")); err != nil {
		t.Fatal(err)
	}
	m.write(m.src, "app.go", "package app // two\n")
	m.write(m.src, "added.go", "package app\n")
	mustGit(t, m.src, "add", "added.go")
	m.mustApply()
	m.has("next apply", "mine.txt", own)
	m.has("next apply", "mirrored.txt", "")
	m.has("next apply", "app.go", "package app // two\n")
	m.has("next apply", "added.go", "package app\n")

	mustGit(t, m.src, "rm", "--quiet", "--force", "added.go")
	m.mustApply()
	m.has("last apply", "mine.txt", own)
	m.has("last apply", "added.go", "")
	if err := m.svc.RestoreMirrorTarget(context.Background(), m.dst, m.branch, m.head); err != nil {
		t.Fatal(err)
	}
	m.has("restore", "mine.txt", own)
	m.has("restore", "app.go", "package app\n")
}

// The source commits, adds or makes a file with the name of an ignored one of the user's.
func TestMirrorDoesNotOverwriteAnIgnoredFile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source func(m *mirrorTest)
	}{
		{"committed", func(m *mirrorTest) { m.commit("mine.txt", "from the source\n") }},
		{"added", func(m *mirrorTest) {
			m.write(m.src, "mine.txt", "from the source\n")
			mustGit(m.t, m.src, "add", "--force", "mine.txt")
		}},
		{"untracked", func(m *mirrorTest) {
			m.commit(".gitignore", "*.log\n")
			m.write(m.src, "mine.txt", "from the source\n")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMirrorTest(t, "mine.txt\n")
			m.write(m.src, "app.go", "package app // one\n")
			m.mustApply()
			m.write(m.dst, "mine.txt", own)
			tc.source(m)
			for range 2 {
				if err := m.apply(); err == nil || !strings.HasPrefix(err.Error(), "mine.txt is a file of your own") {
					t.Errorf("apply = %v, want it to name the file", err)
				}
				m.has("refused apply", "mine.txt", own)
			}
			if err := os.Rename(filepath.Join(m.dst, "mine.txt"), filepath.Join(t.TempDir(), "kept")); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				m.mustApply()
				m.has("after moving it", "mine.txt", "from the source\n")
				m.has("after moving it", "app.go", "package app // one\n")
			}
		})
	}
}

func TestRestoringAMirrorDoesNotOverwriteAnIgnoredFile(t *testing.T) {
	m := newMirrorTest(t, "mine.txt\n")
	mustGit(t, m.src, "rm", "--quiet", "app.go")
	mustGit(t, m.src, "commit", "--quiet", "-m", "remove app.go")
	m.commit(".gitignore", "app.go\n")
	m.mustApply()
	m.write(m.dst, "app.go", own)
	if err := m.svc.RestoreMirrorTarget(context.Background(), m.dst, m.branch, m.head); err == nil || !strings.Contains(err.Error(), "app.go") {
		t.Errorf("restore = %v, want it to name the file", err)
	}
	m.has("refused restore", "app.go", own)
}

// Attachments of the session travel although git ignores them, so every apply finds the ones of the one before.
func TestMirrorBringsAttachmentsAgain(t *testing.T) {
	m := newMirrorTest(t, ".kaji/\n")
	m.write(m.src, protocol.AttachmentUploadDir+"/photo.png", "one\n")
	m.mustApply()
	m.write(m.src, protocol.AttachmentUploadDir+"/photo.png", "two\n")
	m.mustApply()
	m.has("second apply", protocol.AttachmentUploadDir+"/photo.png", "two\n")
}
