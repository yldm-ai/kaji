package server

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/fsevents"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A tree with more files than kqueue may open is watched and not polled, and none of its files is held open.
func TestWorkspaceWatcherOpensNoFilesOnMacOS(t *testing.T) {
	if !fsevents.Prompt() {
		t.Skip("FSEvents answers late on this computer")
	}
	repo := initRepo(t)
	const dirs, perDir = 70, 100
	for i := range dirs {
		dir := filepath.Join(repo, fmt.Sprintf("dir-%d", i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for j := range perDir {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%d", j)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-qm", "many files")
	openFiles := func() int {
		list, _ := os.ReadDir("/dev/fd")
		return len(list)
	}
	before := openFiles()
	var rec statusRecorder
	w, err := newWorkspaceWatcher(git.NewService(), rec.record)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(repo)
	waitForCanary(t, w, repo)
	if w.isDegraded(repo) {
		t.Fatal("the tree is polled")
	}
	if open := openFiles() - before; open > 100 {
		t.Errorf("%d files are open", open)
	}
	if err := os.WriteFile(filepath.Join(repo, "dir-69", "file-99"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, repo, func(st protocol.CheckoutStatus) bool { return st.Dirty })
}

// A build that writes into an ignored folder is no reason to read the status.
func TestWorkspaceWatcherLeavesAnIgnoredBuildAlone(t *testing.T) {
	repo := initRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "ignored", "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := newWorkspaceWatcher(git.NewService(), func(string, protocol.CheckoutStatus) {})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Watch(repo)
	waitForCanary(t, w, repo)
	time.Sleep(4 * watchDebounce)
	touched := make(chan string, 16)
	w.SetOnDirty(func(string) { touched <- "dirty" })
	for i := range 50 {
		if err := os.WriteFile(filepath.Join(repo, "ignored", "out", fmt.Sprint(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-touched:
		t.Fatal("a file in an ignored folder made the root dirty")
	case <-time.After(2 * time.Second):
	}
}
