//go:build unix && !js

package server

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A schedule can name only a folder. Its runs open in the app as the conversations of the folder's workspace.
func TestScheduleRunsInTheWorkspaceOfItsFolder(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	dir := filepath.Join(t.TempDir(), "notes")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	create := func(cwd string) protocol.Schedule {
		t.Helper()
		sc, err := d.schedules.Create(protocol.Schedule{Prompt: "Read the notes", Provider: "demo", Mode: "plan", Cwd: cwd, EveryMs: time.Hour.Milliseconds()})
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	run := func(sc protocol.Schedule) protocol.SessionSnapshot {
		t.Helper()
		started, err := d.schedules.RunOnce(sc.ID)
		if err != nil {
			t.Fatal(err)
		}
		snap, ok := d.sessions.Get(started.SessionID)
		if !ok || snap.Mode != "plan" {
			t.Fatalf("session of the run: %+v", snap)
		}
		return snap
	}
	all := func() []protocol.Workspace {
		t.Helper()
		list, err := d.store.ListWorkspaces(true)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}

	first := create(dir)
	var wg sync.WaitGroup
	ids := make([]string, 2)
	for i, sc := range []protocol.Schedule{first, create(link)} {
		wg.Go(func() { ids[i] = run(sc).WorkspaceID })
	}
	wg.Wait()
	list := all()
	if len(list) != 1 || ids[0] != list[0].ID || ids[1] != list[0].ID {
		t.Fatalf("two runs in one folder got %q of %+v", ids, list)
	}

	if _, err := d.archiveWorkspace(list[0], false, false); err != nil {
		t.Fatal(err)
	}
	if snap := run(create(dir)); snap.WorkspaceID != "" {
		t.Errorf("a run after the workspace was archived is in %q", snap.WorkspaceID)
	}
	if list = all(); len(list) != 1 || !list[0].Archived {
		t.Errorf("a run brought the archived workspace back: %+v", list)
	}

	gone := create(t.TempDir())
	if err := os.Remove(gone.Cwd); err != nil {
		t.Fatal(err)
	}
	if failed, err := d.schedules.RunOnce(gone.ID); err != nil || failed.Status != protocol.ScheduleRunFailed || failed.SessionID != "" {
		t.Errorf("a run in a folder that is gone: %+v, %v", failed, err)
	}
	if n := len(all()); n != 1 {
		t.Errorf("a folder that is gone got a workspace, now %d", n)
	}
}
