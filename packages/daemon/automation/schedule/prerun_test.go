//go:build unix && !js

package schedule

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func hookInput() protocol.ScheduleHookInput {
	return protocol.ScheduleHookInput{ScheduleID: "sched-1", Name: "CI watch", RunID: "run-1", FiredAt: "2026-12-03T09:00:00Z"}
}

func TestRunPreRunExitCodes(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	cases := []struct {
		name, command string
		decision      string
		exitCode      int
		reason        string
	}{
		{name: "exit 0 runs", command: "echo ok", decision: protocol.ScheduleHookRun, exitCode: 0},
		{name: "exit 2 skips", command: "echo nothing new; exit 2", decision: protocol.ScheduleHookSkip, exitCode: 2},
		{name: "other exit blocks", command: "echo boom >&2; exit 3", decision: protocol.ScheduleHookBlock, exitCode: 3, reason: "pre-run command exited with code 3: boom"},
		{name: "missing script blocks", command: "./does-not-exist.sh", decision: protocol.ScheduleHookBlock, exitCode: 127, reason: "pre-run command exited with code 127"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: c.command}, hookInput(), t.TempDir(), nil, nil)
			if res.Decision != c.decision || res.ExitCode != c.exitCode {
				t.Fatalf("decision %q exit %d, want %q exit %d (reason %q)", res.Decision, res.ExitCode, c.decision, c.exitCode, reason)
			}
			if !strings.HasPrefix(reason, c.reason) || (c.reason == "" && reason != "") {
				t.Fatalf("reason %q, want prefix %q", reason, c.reason)
			}
		})
	}
}

func TestRunPreRunGetsContextEnvAndCwd(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	in := hookInput()
	in.WorkingDir = dir
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: `cat > stdin.json; printf '%s|%s' "$KAJI_TEST_VAR" "$(pwd -P)"`}, in, dir, map[string]string{"KAJI_TEST_VAR": "from-workspace"}, nil)
	if res.Decision != protocol.ScheduleHookRun {
		t.Fatalf("decision %q: %s", res.Decision, reason)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if res.StdoutTail != "from-workspace|"+real {
		t.Fatalf("stdout %q", res.StdoutTail)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "stdin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got protocol.ScheduleHookInput
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("stdin is not JSON: %q", raw)
	}
	if got != in {
		t.Fatalf("stdin context %+v, want %+v", got, in)
	}
}

// A POSIX shell's syntax error exits 2, which must fail the run instead of reading as a skip.
func TestRunPreRunSyntaxErrorBlocks(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: `touch ran; if then fi "`}, hookInput(), dir, nil, nil)
	if res.Decision != protocol.ScheduleHookBlock || !strings.HasPrefix(reason, "pre-run command has a shell syntax error") {
		t.Fatalf("decision %q reason %q", res.Decision, reason)
	}
	if res.Transient {
		t.Fatal("a syntax error is never transient")
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("the command ran despite its syntax error")
	}
}

func TestRunPreRunTimeoutKillsProcessGroup(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	var raw []byte
	// On a busy computer the shell may need longer than a short limit to start its child, so the limit grows until the child is there.
	for _, limit := range []time.Duration{400 * time.Millisecond, 3 * time.Second, 15 * time.Second} {
		dir := t.TempDir()
		started := time.Now()
		res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: `sleep 60 & echo $! > child.pid; wait`, TimeoutMs: int(limit.Milliseconds())}, hookInput(), dir, nil, nil)
		if res.Decision != protocol.ScheduleHookBlock || res.ExitCode != -1 || !strings.HasPrefix(reason, "pre-run command timed out after "+limit.String()) {
			t.Fatalf("decision %q exit %d reason %q", res.Decision, res.ExitCode, reason)
		}
		if took := time.Since(started); took > limit+20*time.Second {
			t.Fatalf("timeout of %s took %s", limit, took)
		}
		if raw, _ = os.ReadFile(filepath.Join(dir, "child.pid")); len(raw) > 0 {
			break
		}
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("background child %d survived the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunPreRunMissingCwdBlocks(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: "true"}, hookInput(), filepath.Join(t.TempDir(), "gone"), nil, nil)
	if res.Decision != protocol.ScheduleHookBlock || !strings.HasPrefix(reason, "pre-run command could not start") {
		t.Fatalf("decision %q reason %q", res.Decision, reason)
	}
}

func TestRunPreRunCapsOutput(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	res, _ := runPreRun(context.Background(), protocol.ScheduleHook{Command: `i=0; while [ $i -lt 2000 ]; do echo "line $i"; i=$((i+1)); done; echo last`}, hookInput(), t.TempDir(), nil, nil)
	if len(res.StdoutTail) > protocol.ScheduleHookOutputLimit || !strings.HasSuffix(res.StdoutTail, "last\n") {
		t.Fatalf("stdout tail of %d bytes ends %q", len(res.StdoutTail), res.StdoutTail[len(res.StdoutTail)-10:])
	}
}

// TestCutOutputIsMaskedAsCut runs commands that print more than is kept: the mask has to hear of the cut, and has to see the text before the reason of a failure shortens it.
func TestCutOutputIsMaskedAsCut(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	mask := func(text string, cut bool) string {
		if cut {
			return "cut"
		}
		return strings.ReplaceAll(text, strings.Repeat("k", 300), "[key]")
	}
	for command, want := range map[string]string{"printf 1234567890": "1234567890", "printf 12345678901": "cut", "printf 123456; printf 78901": "cut"} {
		if _, output, _ := RunCheck(context.Background(), command, t.TempDir(), nil, time.Minute, 10, mask); output != want {
			t.Errorf("%s: output %q, want %q", command, output, want)
		}
	}
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: "echo " + strings.Repeat("k", 300) + " >&2; exit 1"}, hookInput(), t.TempDir(), nil, mask)
	if res.StderrTail != "[key]\n" || !strings.HasSuffix(reason, ": [key]") {
		t.Fatalf("stderr %q, reason %q", res.StderrTail, reason)
	}
}

func TestTailBufferKeepsValidTail(t *testing.T) {
	b := &tailBuffer{limit: 4}
	_, _ = b.Write([]byte("ab"))
	_, _ = b.Write([]byte("c日"))
	// "c日" is 4 bytes; the cut keeps them and drops "ab".
	if got := b.String(); got != "c日" {
		t.Fatalf("tail %q", got)
	}
	_, _ = b.Write([]byte("z"))
	if got := b.String(); got != "日z" {
		t.Fatalf("tail %q", got)
	}
	_, _ = b.Write([]byte("y"))
	// The cut splits 日, whose remaining bytes are dropped.
	if got := b.String(); got != "zy" {
		t.Fatalf("tail %q", got)
	}
}

func TestIsTransientHookFailure(t *testing.T) {
	for stderr, want := range map[string]bool{
		"":                                       false,
		"gh: API rate limit exceeded":            true,
		"read tcp: ECONNRESET":                   true,
		"curl: (6) Could not resolve host: x.io": true,
		"HTTP 503 from upstream":                 true,
		"504 Gateway Timeout":                    true,
		"HTTP 401: Bad credentials":              false,
		"sh: 1: Syntax error: unexpected EOF":    false,
		"exit status 1":                          false,
	} {
		if got := isTransientHookFailure(stderr); got != want {
			t.Errorf("isTransientHookFailure(%q) = %v, want %v", stderr, got, want)
		}
	}
}

func TestShouldEscalateTransient(t *testing.T) {
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	o := store.ScheduleHookOutage{FirstFailedAt: start}
	if shouldEscalateTransient(o, start.Add(23*time.Hour)) {
		t.Fatal("escalated before the outage lasted a day")
	}
	if !shouldEscalateTransient(o, start.Add(24*time.Hour)) {
		t.Fatal("did not escalate after a day")
	}
	o.LastEscalatedAt = start.Add(24 * time.Hour)
	if shouldEscalateTransient(o, start.Add(30*time.Hour)) {
		t.Fatal("escalated twice within a day")
	}
	if !shouldEscalateTransient(o, start.Add(48*time.Hour)) {
		t.Fatal("did not escalate again a day later")
	}
}

// TestRunPreRunWithAProcessLeftBehind lets the round run after a command that succeeds and leaves a server in the background, which keeps the command's output open.
func TestRunPreRunWithAProcessLeftBehind(t *testing.T) {
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: "sleep 6 & echo ready"}, hookInput(), t.TempDir(), nil, nil)
	if res.Decision != protocol.ScheduleHookRun || res.ExitCode != 0 || reason != "" {
		t.Fatalf("result = %+v, %q", res, reason)
	}
}

// TestRunCheckWithAProcessLeftBehind is the same for a check.
func TestRunCheckWithAProcessLeftBehind(t *testing.T) {
	code, output, unfinished := RunCheck(context.Background(), "sleep 6 & echo ready", t.TempDir(), nil, time.Minute, 1000, nil)
	if code != 0 || unfinished != "" || strings.TrimSpace(output) != "ready" {
		t.Fatalf("exit code %d, output %q, unfinished %q", code, output, unfinished)
	}
}

// TestRunCheckTellsWhyThereIsNoVerdict keeps a check that says nothing about the work apart from one that failed.
func TestRunCheckTellsWhyThereIsNoVerdict(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	for _, c := range []struct {
		name, command, cwd, unfinished, output string
		timeout                                time.Duration
		code                                   int
	}{
		{name: "failed", command: "echo bad; exit 3", code: 3, output: "bad"},
		{name: "missing command", command: "no-such-command-of-kaji", code: 127, output: "not found"},
		{name: "ended by a signal", command: "echo half; kill -9 $$", code: -1, output: "half\nterminated: signal: killed"},
		{name: "out of time", command: "echo half; sleep 30", timeout: 300 * time.Millisecond, code: -1, unfinished: protocol.ArenaCheckTimedOut, output: "stopped after 300ms"},
		{name: "no folder", command: "true", cwd: "gone", code: -1, unfinished: protocol.ArenaCheckNotStarted, output: "no such file"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, output, unfinished := RunCheck(context.Background(), c.command, filepath.Join(t.TempDir(), c.cwd), nil, cmp.Or(c.timeout, time.Minute), 1000, nil)
			if code != c.code || unfinished != c.unfinished || !strings.Contains(output, c.output) {
				t.Fatalf("exit code %d, output %q, unfinished %q", code, output, unfinished)
			}
		})
	}
}

func TestPreRunDoesNotGetThePasswordOfTheDaemon(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("KAJI_PASSWORD", "opens-the-daemon")
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: `printf '%s' "${KAJI_PASSWORD-none}"`}, hookInput(), t.TempDir(), nil, nil)
	if res.Decision != protocol.ScheduleHookRun || res.StdoutTail != "none" {
		t.Fatalf("decision %q (%s), the command sees %q", res.Decision, reason, res.StdoutTail)
	}
}
