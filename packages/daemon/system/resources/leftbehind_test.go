//go:build linux

package resources

import (
	"os/exec"
	"slices"
	"testing"
	"time"
)

func TestEndLeftBehind(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	start := func(cwd, session string, args ...string) <-chan error {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir, cmd.Env = cwd, append(cmd.Environ(), "KAJI_SESSION_ID="+session)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return done
	}
	mine := start(dir, "se-1", "sleep", "60")
	stubborn := start(dir, "se-2", "sh", "-c", "trap '' TERM; while :; do sleep 0.1; done")
	stay := map[string]<-chan error{
		"of another session": start(dir, "se-3", "sleep", "60"),
		"of nobody":          start(dir, "", "sleep", "60"),
		"in another folder":  start(other, "se-1", "sleep", "60"),
	}
	time.Sleep(200 * time.Millisecond)
	names, err := EndLeftBehind(t.Context(), dir, "KAJI_SESSION_ID", []string{"se-1", "se-2"})
	if err != nil || !slices.Contains(names, "sleep") {
		t.Fatalf("ended %v, %v", names, err)
	}
	for name, done := range map[string]<-chan error{"the program": mine, "the one that ignores the request": stubborn} {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Errorf("%s still runs", name)
		}
	}
	for name, done := range stay {
		select {
		case <-done:
			t.Errorf("the program %s was ended", name)
		default:
		}
	}
}
