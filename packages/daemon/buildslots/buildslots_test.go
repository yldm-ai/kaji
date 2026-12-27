//go:build linux

package buildslots

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func newSlots(t *testing.T, n int) *Slots {
	t.Helper()
	if _, err := exec.LookPath("flock"); err != nil {
		t.Skip("flock is not installed")
	}
	s := New(filepath.Join(t.TempDir(), "slots"))
	if _, err := s.Set(n); err != nil {
		t.Fatal(err)
	}
	return s
}

// The tools of several go commands share the slots, and a lowered number holds for the next tools.
func TestToolsShareTheSlots(t *testing.T) {
	s := newSlots(t, 3)
	dir := t.TempDir()
	tool := filepath.Join(dir, "compile")
	// Each run counts the runs beside it.
	if err := os.WriteFile(tool, []byte("#!/bin/sh\ntouch "+dir+"/run.$$\nls "+dir+" | grep -c '^run' >>"+dir+"/seen\nsleep 0.1\nrm "+dir+"/run.$$\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	most := func() int {
		t.Helper()
		var wg sync.WaitGroup
		for range 12 {
			wg.Go(func() {
				if out, err := exec.Command(s.script(), tool, "-o", "x").CombinedOutput(); err != nil {
					t.Errorf("%v: %s", err, out)
				}
			})
		}
		wg.Wait()
		data, _ := os.ReadFile(filepath.Join(dir, "seen"))
		os.Remove(filepath.Join(dir, "seen"))
		n := 0
		for _, f := range strings.Fields(string(data)) {
			v, _ := strconv.Atoi(f)
			n = max(n, v)
		}
		return n
	}
	if n := most(); n < 2 || n > 3 {
		t.Errorf("%d tools ran at once, want up to 3", n)
	}
	if was, err := s.Set(1); was != 3 || err != nil {
		t.Fatal(was, err)
	}
	if n := most(); n != 1 {
		t.Errorf("%d tools ran at once, want 1", n)
	}
}

func TestToolsRunWithoutTheSlots(t *testing.T) {
	s := newSlots(t, 1)
	lock := exec.Command("flock", filepath.Join(s.dir, "1"), "sleep", "30")
	if err := lock.Start(); err != nil {
		t.Fatal(err)
	}
	defer lock.Wait()
	defer lock.Process.Kill()
	time.Sleep(200 * time.Millisecond)
	run := func(args ...string) error {
		c := exec.Command(s.script(), args...)
		if err := c.Start(); err != nil {
			return err
		}
		timer := time.AfterFunc(5*time.Second, func() { c.Process.Kill() })
		defer timer.Stop()
		return c.Wait()
	}
	vet := filepath.Join(t.TempDir(), "vet")
	if err := os.Symlink("/bin/true", vet); err != nil {
		t.Fatal(err)
	}
	if err := run(vet, "-V=full"); err != nil {
		t.Errorf("the question for the version waited: %v", err)
	}
	if err := run("/bin/true", "x"); err != nil {
		t.Errorf("another tool waited: %v", err)
	}
	if err := os.Remove(filepath.Join(s.dir, "jobs")); err != nil {
		t.Fatal(err)
	}
	if err := run(vet, "x"); err != nil {
		t.Errorf("a tool did not run without the number of slots: %v", err)
	}
}

func TestEnvKeepsTheFlagsOfTheUser(t *testing.T) {
	s := newSlots(t, 4)
	s.Set(1)
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOENV", filepath.Join(t.TempDir(), "env"))
	if err := os.WriteFile(os.Getenv("GOENV"), []byte("GOPROXY=direct\nGOFLAGS=-tags=x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := " -toolexec=" + s.script()
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{nil, "-tags=x -p=4" + tool},
		{map[string]string{"GOFLAGS": "-mod=mod"}, "-mod=mod -p=4" + tool},
		{map[string]string{"GOFLAGS": "-p=2 '-toolexec=a b'"}, "-p=2 '-toolexec=a b'"},
	} {
		if got := s.Env(c.env)["GOFLAGS"]; got != c.want {
			t.Errorf("GOFLAGS of %v = %q, want %q", c.env, got, c.want)
		}
	}
}
