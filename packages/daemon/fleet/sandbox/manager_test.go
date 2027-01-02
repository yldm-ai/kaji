//go:build unix && !js

package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	repoKey = "0123456789abcdef"
	treeKey = "fedcba9876543210"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// bench is a checkout on one side and the options of a host on the other.
type bench struct {
	repo    string
	uploads string
	o       Options
}

func newBench(t *testing.T) *bench {
	t.Helper()
	// What the machine of the test is signed in to is no matter here.
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CODE_OAUTH_TOKEN"} {
		t.Setenv(name, "")
	}
	b := &bench{repo: filepath.Join(t.TempDir(), "shop"), uploads: t.TempDir()}
	write(t, filepath.Join(b.repo, ".gitignore"), "out/\n.env\n")
	write(t, filepath.Join(b.repo, "a.txt"), "one\n")
	write(t, filepath.Join(b.repo, "gone.txt"), "gone\n")
	write(t, filepath.Join(b.repo, "sub", "b.txt"), "b\n")
	gitT(t, b.repo, "init", "--quiet", "-b", "main")
	gitT(t, b.repo, "config", "user.email", "test@kaji.dev")
	gitT(t, b.repo, "config", "user.name", "Kaji Test")
	gitT(t, b.repo, "add", ".")
	gitT(t, b.repo, "commit", "--quiet", "-m", "initial")
	b.o = Options{Dir: filepath.Join(t.TempDir(), "sandbox"), MaxJobs: 2, Home: t.TempDir(), Bundle: func(id string) string { return filepath.Join(b.uploads, id) }}
	return b
}

func (b *bench) open(t *testing.T) *Manager {
	t.Helper()
	m, err := New(b.o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, j := range m.List() {
			_, _ = m.Stop(j.ID)
		}
		m.Close()
	})
	return m
}

// request brings the files as they are to the host and returns what starts line on them.
func (b *bench) request(t *testing.T, m *Manager, line string) protocol.SandboxStartRequest {
	t.Helper()
	id := "sb-" + uuid.NewString()[:13]
	src, err := git.SandboxSnapshot(t.Context(), b.repo, id)
	if err != nil {
		t.Fatal(err)
	}
	have, err := m.Prepare(t.Context(), protocol.SandboxPrepareRequest{Repo: repoKey})
	if err != nil {
		t.Fatal(err)
	}
	if err := src.Bundle(t.Context(), filepath.Join(b.uploads, id), have.Have); err != nil {
		t.Fatal(err)
	}
	if err := src.Forget(t.Context()); err != nil {
		t.Fatal(err)
	}
	return protocol.SandboxStartRequest{ID: id, Repo: repoKey, Tree: treeKey, Commit: src.Commit, Head: src.Head, Command: []string{"/bin/sh", "-c", line}}
}

func (b *bench) start(t *testing.T, m *Manager, line string, change ...func(*protocol.SandboxStartRequest)) string {
	t.Helper()
	req := b.request(t, m, line)
	for _, c := range change {
		c(&req)
	}
	if _, err := m.Start(req); err != nil {
		t.Fatal(err)
	}
	return req.ID
}

// finish reads a command to its end, from offset on.
func finish(t *testing.T, m *Manager, id string, offset int64) (string, protocol.SandboxJob) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var out strings.Builder
	for {
		res, err := m.Read(ctx, protocol.SandboxReadRequest{ID: id, Offset: offset + int64(out.Len()), WaitMs: 5000})
		if err != nil {
			t.Fatalf("read %s: %v, after %q", id, err, out.String())
		}
		out.Write(res.Data)
		if res.End {
			return out.String(), res.Job
		}
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out waiting until " + what)
		}
	}
}

func TestCommandSeesTheFilesAsTheyAre(t *testing.T) {
	t.Setenv("KAJI_TEST_SECRET", "of-the-daemon")
	b := newBench(t)
	m := b.open(t)
	write(t, filepath.Join(b.repo, "a.txt"), "two\n")
	write(t, filepath.Join(b.repo, "new.txt"), "new\n")
	write(t, filepath.Join(b.repo, ".env"), "TOKEN=1\n")
	if err := os.Remove(filepath.Join(b.repo, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	status := gitT(t, b.repo, "status", "--porcelain")
	line := `cat ../a.txt ../new.txt b.txt; LC_ALL=C ls -A ..; echo "[$KAJI_TEST_SECRET][$GREETING]"; git status --porcelain; echo oops >&2; exit 7`
	out, job := finish(t, m, b.start(t, m, line, func(r *protocol.SandboxStartRequest) {
		r.Dir, r.Env = "sub", map[string]string{"GREETING": "hello there"}
	}), 0)
	want := "two\nnew\nb\n.git\n.gitignore\na.txt\nnew.txt\nsub\n[][hello there]\n" + status + "oops\n"
	if out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
	if job.State != protocol.SandboxDone || job.ExitCode == nil || *job.ExitCode != 7 {
		t.Errorf("job = %+v", job)
	}
	if got := gitT(t, b.repo, "status", "--porcelain"); got != status {
		t.Errorf("the checkout here changed: %q, was %q", got, status)
	}
	// The variables may be secrets and are not kept.
	raw, err := os.ReadFile(filepath.Join(m.jobDir(job.ID), "job.json"))
	if err != nil || strings.Contains(string(raw), "hello there") {
		t.Errorf("record = %s, %v", raw, err)
	}
}

func TestNextCommandReusesWhatTheLastOneBuilt(t *testing.T) {
	b := newBench(t)
	m := b.open(t)
	if _, job := finish(t, m, b.start(t, m, "mkdir out && echo cached >out/cache && echo changed >a.txt && touch stray"), 0); *job.ExitCode != 0 {
		t.Fatalf("job = %+v", job)
	}
	write(t, filepath.Join(b.repo, "next.txt"), "next\n")
	req := b.request(t, m, "cat out/cache a.txt next.txt; ls stray")
	if info, err := os.Stat(filepath.Join(b.uploads, req.ID)); err != nil || info.Size() > 2000 {
		t.Errorf("the second upload is %v, %v; the history was there already", info, err)
	}
	if _, err := m.Start(req); err != nil {
		t.Fatal(err)
	}
	out, job := finish(t, m, req.ID, 0)
	if !strings.HasPrefix(out, "cached\none\nnext\n") || *job.ExitCode == 0 {
		t.Errorf("output = %q, job = %+v", out, job)
	}
}

func TestCommandOutlivesTheDaemon(t *testing.T) {
	b := newBench(t)
	first := b.open(t)
	release := filepath.Join(t.TempDir(), "go")
	id := b.start(t, first, "echo begun; while [ ! -e '"+release+"' ]; do sleep 0.1; done; echo ended; exit 3")
	var offset int64
	until(t, "the command began", func() bool {
		res, err := first.Read(t.Context(), protocol.SandboxReadRequest{ID: id})
		offset = int64(len(res.Data))
		return err == nil && string(res.Data) == "begun\n"
	})
	queued := b.start(t, first, "echo second")
	first.Close()

	second := b.open(t)
	if job, err := second.Job(id); err != nil || job.State != protocol.SandboxRunning {
		t.Fatalf("after the restart: %+v, %v", job, err)
	}
	write(t, release, "")
	out, job := finish(t, second, id, offset)
	if out != "ended\n" || job.State != protocol.SandboxDone || *job.ExitCode != 3 {
		t.Errorf("output = %q, job = %+v", out, job)
	}
	if out, job := finish(t, second, queued, 0); out != "second\n" || *job.ExitCode != 0 {
		t.Errorf("the one that waited: %q, %+v", out, job)
	}
}

func TestCommandThatEndedWithoutADaemon(t *testing.T) {
	b := newBench(t)
	first := b.open(t)
	release := filepath.Join(t.TempDir(), "go")
	id := b.start(t, first, "while [ ! -e '"+release+"' ]; do sleep 0.1; done; echo ended; exit 4")
	until(t, "it runs", func() bool { j, _ := first.Job(id); return j.State == protocol.SandboxRunning })
	first.Close()
	write(t, release, "")
	until(t, "it ended", func() bool { _, err := os.Stat(filepath.Join(first.jobDir(id), "exit")); return err == nil })
	before := time.Now()
	if out, job := finish(t, b.open(t), id, 0); job.EndedAt == nil || job.EndedAt.After(before) || out != "ended\n" || job.ExitCode == nil || *job.ExitCode != 4 {
		t.Errorf("output = %q, job = %+v", out, job)
	}
}

func TestStopAndTimeLimitEndTheChildrenToo(t *testing.T) {
	for _, state := range []string{protocol.SandboxStopped, protocol.SandboxTimedOut} {
		t.Run(state, func(t *testing.T) {
			b := newBench(t)
			m := b.open(t)
			id := b.start(t, m, "sleep 300 & echo $!; wait", func(r *protocol.SandboxStartRequest) {
				if state == protocol.SandboxTimedOut {
					r.TimeoutSeconds = 1
				}
			})
			var child int
			until(t, "the child started", func() bool {
				res, _ := m.Read(t.Context(), protocol.SandboxReadRequest{ID: id})
				child, _ = strconv.Atoi(strings.TrimSpace(string(res.Data)))
				return child > 0
			})
			if state == protocol.SandboxStopped {
				if _, err := m.Stop(id); err != nil {
					t.Fatal(err)
				}
			}
			if _, job := finish(t, m, id, 0); job.State != state || job.ExitCode != nil {
				t.Errorf("job = %+v", job)
			}
			until(t, "the child is gone", func() bool { return !alive(child, time.Time{}) })
		})
	}
}

func TestCommandsWaitForAPlace(t *testing.T) {
	b := newBench(t)
	m := b.open(t)
	other := func(key string) func(*protocol.SandboxStartRequest) {
		return func(r *protocol.SandboxStartRequest) { r.Tree = key }
	}
	running := b.start(t, m, "sleep 300")
	sameFiles := b.start(t, m, "echo same")
	otherFiles := b.start(t, m, "sleep 300", other("aaaaaaaaaaaaaaaa"))
	full := b.start(t, m, "echo full", other("bbbbbbbbbbbbbbbb"))
	state := func(id string) string { j, _ := m.Job(id); return j.State }
	until(t, "two run", func() bool {
		return state(running) == protocol.SandboxRunning && state(otherFiles) == protocol.SandboxRunning
	})
	if state(sameFiles) != protocol.SandboxQueued || state(full) != protocol.SandboxQueued || m.Active() != 4 {
		t.Errorf("same files %s, no place %s, %d active", state(sameFiles), state(full), m.Active())
	}
	if _, err := m.Stop(otherFiles); err != nil {
		t.Fatal(err)
	}
	if out, _ := finish(t, m, full, 0); out != "full\n" {
		t.Errorf("output = %q", out)
	}
	if state(sameFiles) != protocol.SandboxQueued {
		t.Errorf("two commands share the files: %s", state(sameFiles))
	}
	if job, err := m.Stop(sameFiles); err != nil || job.State != protocol.SandboxStopped {
		t.Errorf("stop of one that waits: %+v, %v", job, err)
	}
	if _, err := m.Stop(running); err != nil {
		t.Fatal(err)
	}
	until(t, "nothing is left", func() bool { return m.Active() == 0 })
	if m.LastEnd().IsZero() {
		t.Error("the end of the last command is unknown")
	}
}

func TestStartTwiceRunsOnce(t *testing.T) {
	b := newBench(t)
	m := b.open(t)
	runs := filepath.Join(t.TempDir(), "runs")
	req := b.request(t, m, "echo run >>'"+runs+"'")
	for range 2 {
		if _, err := m.Start(req); err != nil {
			t.Fatal(err)
		}
	}
	finish(t, m, req.ID, 0)
	if _, err := m.Start(req); err != nil {
		t.Error(err)
	}
	if raw, _ := os.ReadFile(runs); string(raw) != "run\n" {
		t.Errorf("runs = %q", raw)
	}
	req.Command = []string{"true"}
	if _, err := m.Start(req); err == nil {
		t.Error("another command got the ID")
	}
}

func TestHostWithASubscriptionRunsNothing(t *testing.T) {
	b := newBench(t)
	m := b.open(t)
	req := b.request(t, m, "true")
	write(t, filepath.Join(b.o.Home, ".claude", ".credentials.json"), `{"claudeAiOauth":{"accessToken":"secret-value"}}`)
	if _, err := m.Prepare(t.Context(), protocol.SandboxPrepareRequest{Repo: repoKey}); err == nil {
		t.Error("prepare went on")
	}
	_, err := m.Start(req)
	if err == nil || !strings.Contains(err.Error(), ".credentials.json") || strings.Contains(err.Error(), "secret-value") {
		t.Errorf("err = %v", err)
	}
	if len(m.List()) != 0 {
		t.Errorf("jobs = %+v", m.List())
	}
}

func TestStartRefusesWhatIsNotSafe(t *testing.T) {
	b := newBench(t)
	m := b.open(t)
	good := b.request(t, m, "true")
	for name, change := range map[string]func(*protocol.SandboxStartRequest){
		"id":      func(r *protocol.SandboxStartRequest) { r.ID = "../../etc" },
		"repo":    func(r *protocol.SandboxStartRequest) { r.Repo = "../x" },
		"tree":    func(r *protocol.SandboxStartRequest) { r.Tree = "" },
		"commit":  func(r *protocol.SandboxStartRequest) { r.Commit = "--upload-pack=x" },
		"head":    func(r *protocol.SandboxStartRequest) { r.Head = "main" },
		"dir":     func(r *protocol.SandboxStartRequest) { r.Dir = "../other" },
		"command": func(r *protocol.SandboxStartRequest) { r.Command = nil },
		"env":     func(r *protocol.SandboxStartRequest) { r.Env = map[string]string{"A=B": "c"} },
	} {
		req := good
		change(&req)
		if _, err := m.Start(req); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := m.Job("sb-nothing-here"); !errors.Is(err, ErrUnknownJob) {
		t.Errorf("err = %v", err)
	}
	// The files have to be those that the request names.
	good.Commit = strings.Repeat("a", 40)
	if _, err := m.Start(good); err != nil {
		t.Fatal(err)
	}
	if _, job := finish(t, m, good.ID, 0); job.State != protocol.SandboxFailed || job.Error == "" {
		t.Errorf("job = %+v", job)
	}
}

func TestOldCommandsAndFilesGo(t *testing.T) {
	b := newBench(t)
	m := b.open(t)
	old := b.start(t, m, "echo old")
	finish(t, m, old, 0)
	m.mu.Lock()
	past := time.Now().Add(-keepTrees - time.Hour)
	m.jobs[old].EndedAt = &past
	m.mu.Unlock()
	if err := os.Chtimes(m.treeDir(treeKey), past, past); err != nil {
		t.Fatal(err)
	}
	m.sweep()
	if _, err := m.Job(old); !errors.Is(err, ErrUnknownJob) {
		t.Errorf("err = %v", err)
	}
	for _, dir := range []string{m.jobDir(old), m.treeDir(treeKey)} {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", dir, err)
		}
	}
	// The next command gets its files anew.
	if out, _ := finish(t, m, b.start(t, m, "cat a.txt"), 0); out != "one\n" {
		t.Errorf("output = %q", out)
	}
}

// After a restart of the computer the number of a command may belong to another program.
func TestACommandThatIsGoneLeavesTheProgramWithItsNumberAlone(t *testing.T) {
	b := newBench(t)
	other := exec.Command("sleep", "60")
	other.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	go func() {
		_ = other.Wait()
		close(gone)
	}()
	t.Cleanup(func() {
		_ = other.Process.Kill()
		<-gone
	})
	started := time.Now().Add(-time.Hour).UTC()
	id := "sb-before-the-restart"
	raw, err := json.Marshal(record{
		SandboxJob: protocol.SandboxJob{ID: id, State: protocol.SandboxRunning, Command: []string{"make"}, CreatedAt: started, StartedAt: &started},
		Repo:       repoKey, Tree: treeKey, PID: other.Process.Pid, Born: started,
	})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(b.o.Dir, "jobs", id, "job.json"), string(raw))
	m := b.open(t)
	deadline := time.Now().Add(10 * time.Second)
	for {
		job, err := m.Job(id)
		if err != nil {
			t.Fatal(err)
		}
		if job.Ended() {
			if job.State != protocol.SandboxFailed {
				t.Fatalf("state = %q, want failed", job.State)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the command that is gone did not end")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case <-gone:
		t.Fatal("the other program was killed")
	case <-time.After(300 * time.Millisecond):
	}
}
