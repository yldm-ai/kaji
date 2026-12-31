//go:build !js && !windows

package scripts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func adoptionPair(t *testing.T, command string) (old, next *Manager, cwd string, st protocol.ScriptStatus) {
	t.Helper()
	cwd = t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    type: service\n    command: "+command+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old = NewManager(nil)
	t.Cleanup(old.StopAll)
	st, err := old.Start("w", cwd, "dev")
	if err != nil {
		t.Fatal(err)
	}
	old.HandOver()
	next = NewManager(nil)
	t.Cleanup(next.Close)
	red := secrets.NewRedactor(map[string]string{"TOKEN": "hunter2"})
	next.SetOutputRedactor(func(string) *secrets.Redactor { return red })
	return old, next, cwd, st
}

func only(t *testing.T, m *Manager, cwd string) protocol.ScriptStatus {
	t.Helper()
	list, err := m.ListStatuses("w", cwd)
	if err != nil || len(list) != 1 {
		t.Fatalf("scripts %+v, %v", list, err)
	}
	return list[0]
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out: " + what)
		}
	}
}

func TestAdoptedScriptIsShownAndStopped(t *testing.T) {
	old, next, cwd, started := adoptionPair(t, `"echo token hunter2; sleep 60"`)
	next.Adopt(old.Handed())
	if st := only(t, next, cwd); !st.Running || st.PID != started.PID || st.Port != started.Port {
		t.Fatalf("adopted %+v, started %+v", st, started)
	}
	eventually(t, "the output arrives, redacted", func() bool {
		return strings.Contains(only(t, next, cwd).OutputTail, "token "+protocol.RedactedMarker("TOKEN"))
	})
	out, err := next.Output(protocol.ScriptOutputRequest{WorkspaceID: "w", Cwd: cwd, ScriptID: "dev"})
	if want := "token " + protocol.RedactedMarker("TOKEN") + "\n"; err != nil || out.Output != want || out.Skipped != 0 {
		t.Fatalf("output %+v, %v, want %q", out, err, want)
	}
	if err := next.Stop("w", cwd, "dev"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the script ends", func() bool { return !only(t, next, cwd).Running })
}

func TestRestartingAnAdoptedScriptKeepsItsPort(t *testing.T) {
	old, next, cwd, started := adoptionPair(t, `"sleep 60"`)
	next.Adopt(old.Handed())
	again, err := next.Start("w", cwd, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if again.PID == started.PID || again.Port != started.Port || !again.Running {
		t.Fatalf("restarted %+v, was %+v", again, started)
	}
}

func TestNothingAScriptWritesIsLostWhileItIsHandedOver(t *testing.T) {
	old, next, cwd, _ := adoptionPair(t, `"echo one; sleep 1; echo two; exit 3"`)
	handed := old.Handed()
	if len(handed) != 1 || !handed[0].Status.Running {
		t.Fatalf("handed over %+v", handed)
	}
	// It writes and ends while no daemon reads.
	eventually(t, "the script ends", func() bool { return !old.Handed()[0].Status.Running })
	next.Adopt(old.Handed())
	eventually(t, "the end is told", func() bool { return !only(t, next, cwd).Running })
	st := only(t, next, cwd)
	if st.ExitCode == nil || *st.ExitCode != 3 || !strings.Contains(st.OutputTail, "one\ntwo\n") {
		t.Fatalf("after the end: %+v", st)
	}
}

func TestAnEndedScriptIsNotHandedOver(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: exit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	t.Cleanup(m.Close)
	if _, err := m.Start("w", cwd, "dev"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the script ends", func() bool { return !only(t, m, cwd).Running })
	eventually(t, "the end is reported", func() bool { return closed(m.running["w:dev"].ended) })
	m.HandOver()
	if handed := m.Handed(); len(handed) != 0 {
		t.Fatalf("handed over %+v", handed)
	}
}

func TestScriptsOfADirectoryWithoutWorkspaceAreAdopted(t *testing.T) {
	old, next := NewManager(nil), NewManager(nil)
	t.Cleanup(old.StopAll)
	t.Cleanup(next.Close)
	var dirs [2]string
	for i := range dirs {
		dirs[i] = t.TempDir()
		if err := os.WriteFile(filepath.Join(dirs[i], "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: sleep 60\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := old.Start("", dirs[i], "dev"); err != nil {
			t.Fatal(err)
		}
	}
	next.SetWorkspaceDir(func(workspaceID string) string {
		if workspaceID == "w" {
			return dirs[0]
		}
		return ""
	})
	old.HandOver()
	next.Adopt(old.Handed())
	running := func(m *Manager, workspaceID, dir string) bool {
		list, err := m.ListStatuses(workspaceID, dir)
		if err != nil || len(list) != 1 {
			t.Fatalf("scripts %+v, %v", list, err)
		}
		return list[0].Running
	}
	for _, dir := range dirs {
		if !running(next, "", dir) {
			t.Fatalf("the script in %s is not adopted", dir)
		}
	}
	// The first directory becomes a workspace, which takes its script over.
	if !running(next, "w", dirs[0]) {
		t.Fatal("the new workspace does not see its script")
	}
	if err := next.Stop("w", dirs[0], "dev"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the script ends", func() bool { return !running(next, "w", dirs[0]) })
	if !running(next, "", dirs[1]) {
		t.Fatal("the script of the other directory ended too")
	}
}

// A script that is started while the daemon already gives its scripts away goes with them, and the daemon does not wait for its end.
func TestAScriptStartedDuringTheHandOverIsAdopted(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: echo here; sleep 60\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old, next := NewManager(nil), NewManager(nil)
	t.Cleanup(old.StopAll)
	t.Cleanup(next.Close)
	old.HandOver()
	started, err := old.Start("w", cwd, "dev")
	if err != nil {
		t.Fatal(err)
	}
	handed := make(chan []Handed, 1)
	go func() { handed <- old.Handed() }()
	select {
	case list := <-handed:
		next.Adopt(list)
	case <-time.After(10 * time.Second):
		t.Fatal("the hand-over waits for the script to end")
	}
	if st := only(t, next, cwd); !st.Running || st.PID != started.PID {
		t.Fatalf("adopted %+v, started %+v", st, started)
	}
	eventually(t, "the output arrives", func() bool { return strings.Contains(only(t, next, cwd).OutputTail, "here") })
}

// Restarting a script waits for its old process, and the daemon can close meanwhile.
func TestNoScriptStartsOnceTheManagerIsClosed(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: echo x >> ran; sleep 60\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	t.Cleanup(m.StopAll)
	m.Close()
	if st, err := m.Start("w", cwd, "dev"); err == nil {
		t.Fatalf("started %+v", st)
	}
	if list := m.Running(); len(list) != 0 {
		t.Fatalf("left running: %+v", list)
	}
}
