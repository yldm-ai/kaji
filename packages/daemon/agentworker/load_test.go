//go:build unix && !ios && !android

package agentworker_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Many sessions in worktrees of one repository, each with prompts waiting behind a running turn, keep every prompt, in order and once, while daemons come and go.
func TestManySessionsKeepTheirPromptsAcrossRestarts(t *testing.T) {
	const sessions, queued = 8, 4
	f := newFixture(t)
	repo := filepath.Join(f.home, "repo")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "start")
	ids, trees := make([]string, sessions), make([]string, sessions)
	for i := range sessions {
		trees[i] = filepath.Join(f.home, fmt.Sprintf("tree-%d", i))
		git("worktree", "add", "-q", "--detach", trees[i])
	}
	var wg sync.WaitGroup
	for i := range sessions {
		wg.Go(func() {
			a, err := f.cl.CreateSession(f.ctx, protocol.CreateSessionRequest{Cwd: trees[i], Config: protocol.SessionConfig{Provider: "claude"}, Prompt: "steps"})
			if err != nil {
				t.Errorf("create session %d: %v", i, err)
				return
			}
			ids[i] = a.ID
			for n := range queued {
				if _, err := f.cl.SendMessage(f.ctx, protocol.SendSessionMessageRequest{SessionID: a.ID, Text: fmt.Sprintf("a%d-q%d", i, n)}); err != nil {
					t.Errorf("session %d: %v", i, err)
				}
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	for _, id := range ids {
		f.awaitLines(id, 3)
	}
	f.restart()
	// The turns end, and the queues drain, while the daemon is replaced again.
	for _, tree := range trees {
		if err := os.WriteFile(filepath.Join(tree, "go-steps"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		time.Sleep(60 * time.Millisecond)
		f.restart()
	}
	for i, id := range ids {
		want := slices.Clone(stepsDone)
		for n := range queued {
			text := fmt.Sprintf("a%d-q%d", i, n)
			want = append(want, "user_message: "+text, "assistant_message: "+text)
		}
		f.await(id, "its queue", func(a protocol.SessionSnapshot) bool {
			return idle(a) && len(a.QueuedMessages) == 0 && len(f.lines(id)) >= len(want)
		})
		f.expect(id, want...)
	}
}

// An idle worker whose harness ends without a daemon has nothing to deliver and ends too.
func TestIdleWorkerEndsWithoutADaemon(t *testing.T) {
	f := newFixture(t)
	id := f.session("hello")
	a := f.await(id, "the turn", idle)
	_, pid, _ := strings.Cut(a.LastAssistantText, " pid ")
	// The worker looks at its harness every second, and hears that the outcome is stored just after the session reads as idle; until then it rightly keeps it.
	time.Sleep(1500 * time.Millisecond)
	f.stop()
	var harness int
	if _, err := fmt.Sscan(pid, &harness); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(harness, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if len(f.workers()) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the idle worker waits for a daemon with nothing to deliver")
}

// The error of a turn whose worker broke down says what the worker printed last.
func TestErrorOfABrokenWorkerSaysWhy(t *testing.T) {
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	// SIGQUIT makes the Go runtime report and exit, as a panic does.
	if err := syscall.Kill(f.workers()[0], syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}
	a := f.await(id, "the turn to fail", func(a protocol.SessionSnapshot) bool { return a.Status == protocol.SessionStatusError })
	if !strings.Contains(a.LastError, "SIGQUIT") {
		t.Fatalf("error: %s", a.LastError)
	}
}
