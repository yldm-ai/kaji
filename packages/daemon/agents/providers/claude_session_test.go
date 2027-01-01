//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type recordingReporter struct {
	mu         sync.Mutex
	background [][]BackgroundWorkInput
	subagents  []SubagentEvent
}

func (r *recordingReporter) OnBackgroundWork(items []BackgroundWorkInput) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.background = append(r.background, append([]BackgroundWorkInput(nil), items...))
}

func (r *recordingReporter) OnSubagent(ev SubagentEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.subagents = append(r.subagents, ev)
}

func (r *recordingReporter) lastBackground() []BackgroundWorkInput {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.background) == 0 {
		return nil
	}
	return r.background[len(r.background)-1]
}

func (r *recordingReporter) snapshotSubagents() []SubagentEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]SubagentEvent(nil), r.subagents...)
}

// TestClaudeSessionHelper emulates an interactive stream-json Claude process that stays alive across turns.
func TestClaudeSessionHelper(t *testing.T) {
	if os.Getenv("KAJI_CLAUDE_SESSION_HELPER") != "1" {
		return
	}
	runFakeClaudeSession()
	os.Exit(0)
}

func writeClaudeSessionWrapper(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "fake-claude-session.sh")
	body := fmt.Sprintf("#!/bin/sh\nexport KAJI_CLAUDE_SESSION_HELPER=1\nexec %q -test.run=TestClaudeSessionHelper -- \"$@\"\n", exe)
	if err := writeProgram(script, body); err != nil {
		t.Fatal(err)
	}
	return script
}

func runFakeClaudeSession() {
	enc := json.NewEncoder(os.Stdout)
	var mu sync.Mutex
	emit := func(v map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		v["session_id"] = "sess-live"
		_ = enc.Encode(v)
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	turn := 0
	var hooks any
	for sc.Scan() {
		var msg map[string]any
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch msg["type"] {
		case "control_request":
			req, _ := msg["request"].(map[string]any)
			if req["subtype"] == "initialize" {
				hooks = req["hooks"]
			}
			emit(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": msg["request_id"]}})
			if req["subtype"] == "interrupt" {
				emit(map[string]any{"type": "result", "subtype": "error_during_execution"})
			}
			if req["subtype"] == "stop_task" {
				emit(map[string]any{"type": "system", "subtype": "task_notification", "task_id": req["task_id"], "status": "killed"})
				emit(map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": []any{}})
			}
		case "control_response":
			// The answer to a hook: the turn says it.
			resp, _ := msg["response"].(map[string]any)
			answer, _ := json.Marshal(resp["response"])
			emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": string(answer)}}}})
			emit(map[string]any{"type": "result", "subtype": "success"})
		case "user":
			turn++
			emit(map[string]any{"type": "system", "subtype": "init"})
			if m, _ := msg["message"].(map[string]any); m != nil {
				if text, _ := m["content"].(string); strings.HasPrefix(text, "hook ") {
					request := map[string]any{"subtype": "hook_callback"}
					if hooks == nil {
						emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": "no hooks"}}}})
						emit(map[string]any{"type": "result", "subtype": "success"})
					} else if json.Unmarshal([]byte(strings.TrimPrefix(text, "hook ")), &request) == nil {
						emit(map[string]any{"type": "control_request", "request_id": "hook-1", "request": request})
					}
					continue
				}
			}
			if m, _ := msg["message"].(map[string]any); m["content"] == "hang" {
				// Keep working until interrupted.
				emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": "working"}}}})
				continue
			}
			if turn == 1 {
				emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_use", "id": "toolu_task", "name": "Task", "input": map[string]any{"description": "Map the repo", "subagent_type": "Explore", "prompt": "look around"}},
				}}})
				emit(map[string]any{"type": "system", "subtype": "task_started", "task_id": "agent-task", "tool_use_id": "toolu_task", "task_type": "local_agent", "subagent_type": "Explore", "description": "Map the repo"})
				emit(map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_task", "message": map[string]any{"id": "m-child", "model": "claude-haiku-4-5-20251001", "content": []any{
					map[string]any{"type": "tool_use", "id": "toolu_child_ls", "name": "Bash", "input": map[string]any{"command": "ls"}},
				}}})
				emit(map[string]any{"type": "user", "parent_tool_use_id": "toolu_task", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "toolu_child_ls", "content": "main.go"},
				}}})
				emit(map[string]any{"type": "assistant", "parent_tool_use_id": "toolu_task", "message": map[string]any{"id": "m-child2", "content": []any{
					map[string]any{"type": "text", "text": "child report"},
				}}})
				emit(map[string]any{"type": "system", "subtype": "task_notification", "task_id": "agent-task", "tool_use_id": "toolu_task", "status": "completed"})
				emit(map[string]any{"type": "user", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "toolu_task", "content": "child report"},
				}}})
				emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_use", "id": "toolu_bg", "name": "Bash", "input": map[string]any{"command": "sleep 100", "description": "Long sleep", "run_in_background": true}},
				}}})
				emit(map[string]any{"type": "system", "subtype": "task_started", "task_id": "bash-1", "tool_use_id": "toolu_bg", "task_type": "local_bash", "is_backgrounded": true})
				emit(map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": []any{
					map[string]any{"task_id": "bash-1", "task_type": "local_bash"},
					map[string]any{"task_id": "agent-x", "task_type": "local_agent"},
				}})
				emit(map[string]any{"type": "user", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "toolu_bg", "content": "Command running in background with ID: bash-1. Output is being written to: " + claudeTestOutput() + ". You will be notified when it completes."},
				}}})
			}
			emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": fmt.Sprintf("turn %d pid %d", turn, os.Getpid())},
			}}})
			emit(map[string]any{"type": "result", "subtype": "success", "total_cost_usd": 0.01, "usage": map[string]any{"input_tokens": 10, "output_tokens": 2}})
		}
	}
}

// claudeTestOutput is where the test's Claude says that the background command writes to.
func claudeTestOutput() string {
	return filepath.Join(os.TempDir(), "claude tests", "tasks", "bash-1.output")
}

func TestClaudeOutputFile(t *testing.T) {
	const told = "Command running in background with ID: b1. " + claudeOutputMark
	dir := filepath.Join(os.TempDir(), "tasks")
	for text, want := range map[string]string{
		told + filepath.Join(dir, "b1.output") + ". You will be notified.": filepath.Join(dir, "b1.output"),
		told + filepath.Join(dir, "b1.output"):                             filepath.Join(dir, "b1.output"),
		told + filepath.Join(dir, "b2.output"):                             "",
		told + "tasks/b1.output":                                           "",
		told + filepath.Join(dir, "secret") + "\nb1.output":                "",
		"b1.output": "",
	} {
		if got := claudeOutputFile(text, "b1"); got != want {
			t.Errorf("%q names %q, want %q", text, got, want)
		}
	}
}

func TestClaudeSessionPersistsAcrossTurnsWithBackgroundWorkAndSubagents(t *testing.T) {
	bin := writeClaudeSessionWrapper(t)
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	t.Cleanup(func() { cl.CloseSession("se-1") })
	reporter := &recordingReporter{}
	allow := func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}
	req := TurnRequest{SessionID: "se-1", Cwd: t.TempDir(), Prompt: "first", AskPermission: allow, Background: reporter}

	sink1 := newRecordingSink()
	res1, err := cl.RunTurn(context.Background(), req, sink1)
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if res1.Persistence == nil || res1.Persistence.ProviderSessionID != "sess-live" {
		t.Fatalf("turn 1 persistence: %+v", res1.Persistence)
	}
	if !strings.HasPrefix(res1.LastText, "turn 1 pid ") {
		t.Fatalf("turn 1 text: %q", res1.LastText)
	}
	if sink1.tools["toolu_task"] != protocol.ToolCallCompleted || sink1.tools["toolu_bg"] != protocol.ToolCallCompleted {
		t.Fatalf("parent tool cards: %+v", sink1.tools)
	}
	if _, leaked := sink1.tools["toolu_child_ls"]; leaked {
		t.Fatal("a subagent's tool call leaked into the parent timeline")
	}

	bg := reporter.lastBackground()
	if len(bg) != 1 || bg[0].ID != "bash-1" || bg[0].Kind != protocol.BackgroundWorkKindShell || !bg[0].CanStop || bg[0].Command != "sleep 100" || bg[0].Description != "Long sleep" || bg[0].OutputFile != claudeTestOutput() {
		t.Fatalf("background inventory must list the shell with its command and skip subagent tasks: %+v", bg)
	}

	var status protocol.ProviderSubagentStatus
	var model string
	var childItems []*protocol.TimelineItem
	for _, ev := range reporter.snapshotSubagents() {
		if ev.ID != "toolu_task" {
			t.Fatalf("unexpected subagent id %q", ev.ID)
		}
		if ev.Type == SubagentUpsert && ev.Status != "" {
			status = ev.Status
		}
		if ev.Type == SubagentUpsert && ev.Subtitle != "" {
			model = ev.Subtitle
		}
		if ev.Type == SubagentUpsert && ev.Title != "" && ev.Title != "Explore" {
			t.Fatalf("subagent title %q", ev.Title)
		}
		if ev.Type == SubagentTimeline {
			childItems = append(childItems, ev.Item)
		}
	}
	if status != protocol.ProviderSubagentCompleted {
		t.Fatalf("task_notification must complete the subagent, got %q", status)
	}
	if model != "Haiku 4.5" {
		t.Fatalf("the subagent runs %q, want the model that answered", model)
	}
	if len(childItems) != 3 || childItems[0].ToolStatus != protocol.ToolCallRunning || childItems[1].ID != "toolu_child_ls" || childItems[1].ToolStatus != protocol.ToolCallCompleted || childItems[1].Detail.Command != "ls" || childItems[2].Text != "child report" {
		t.Fatalf("child timeline: %+v", childItems)
	}

	// The second turn reuses the same process: the background shell is still alive.
	req.Prompt = "second"
	req.Resume = res1.Persistence
	res2, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	pid1 := strings.TrimPrefix(res1.LastText, "turn 1 pid ")
	if res2.LastText != "turn 2 pid "+pid1 {
		t.Fatalf("second turn must run on the same process: %q vs pid %s", res2.LastText, pid1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.StopBackgroundWork(ctx, "se-1", "bash-1"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if bg := reporter.lastBackground(); len(bg) != 0 {
		t.Fatalf("stopped shell still listed: %+v", bg)
	}
	if err := cl.StopBackgroundWork(ctx, "se-1", "bash-1"); err == nil {
		t.Fatal("stopping work that is gone must fail")
	}

	// A different model needs a new process.
	req.Model = "claude-haiku-4-5"
	res3, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	if strings.HasSuffix(res3.LastText, "pid "+pid1) {
		t.Fatalf("a changed model must start a new process: %q", res3.LastText)
	}
}

// A process of Claude Code counts from zero, or from the cost that the last one saved in the transcript, while the session's counter goes on.
func TestClaudeCostGoesOnInANewProcess(t *testing.T) {
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: writeClaudeSessionWrapper(t)})
	t.Cleanup(func() { cl.CloseSession("se-cost") })
	allow := func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}
	home := t.TempDir()
	transcripts := filepath.Join(home, "projects", "-work")
	if err := os.MkdirAll(transcripts, 0o700); err != nil {
		t.Fatal(err)
	}
	save := func(cost string) {
		if err := os.WriteFile(filepath.Join(transcripts, "sess-live.jsonl"), []byte(`{"type":"cost-state","totalCostUSD":`+cost+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	req := TurnRequest{SessionID: "se-cost", Cwd: t.TempDir(), Prompt: "go", AskPermission: allow, Background: &recordingReporter{}, Launch: LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": home}}}
	// The test's Claude tells 0.01 after every turn, so the counter of its process stands still.
	for _, step := range []struct {
		what  string
		do    func()
		soFar float64
		want  float64
	}{
		{"first turn", func() {}, 0, 0.01},
		{"same process", func() {}, 0.01, 0.01},
		{"another model", func() { req.Model = "claude-haiku-4-5" }, 0.01, 0.02},
		{"released process", func() { cl.CloseSession("se-cost") }, 0.02, 0.03},
		{"process that counts on", func() { cl.CloseSession("se-cost"); save("0.004") }, 0.03, 0.036},
	} {
		step.do()
		req.CostSoFar = step.soFar
		res, err := cl.RunTurn(context.Background(), req, newRecordingSink())
		if err != nil || res.Usage == nil {
			t.Fatalf("%s: %+v, %v", step.what, res, err)
		}
		if got := res.Usage.TotalCostUSD; math.Abs(got-step.want) > 1e-9 {
			t.Errorf("%s: the session cost %v so far, want %v", step.what, got, step.want)
		}
		req.Resume = res.Persistence
	}
}

func TestClaudeOneShotCostGoesOn(t *testing.T) {
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: scriptedAgent(t, `echo '{"type":"result","subtype":"success","result":"ok","total_cost_usd":0.5}'
`)})
	res, err := cl.RunTurn(t.Context(), TurnRequest{SessionID: "se-once", Cwd: t.TempDir(), Prompt: "go", CostSoFar: 2}, newRecordingSink())
	if err != nil || res.Usage == nil || res.Usage.TotalCostUSD != 2.5 {
		t.Fatalf("%+v, %v, want a cost of 2.5 so far", res.Usage, err)
	}
}

func TestClaudeNormalizeTaskToolIsSubagent(t *testing.T) {
	d := normalizeToolDetail("Task", map[string]any{"description": "Map", "prompt": "go"})
	if d.Type != protocol.ToolDetailSubAgent || d.Description != "Map" {
		t.Fatalf("unexpected detail %+v", d)
	}
	if mapClaudeTaskStatus("killed") != protocol.ProviderSubagentCanceled || mapClaudeTaskStatus("paused") != protocol.ProviderSubagentRunning || mapClaudeTaskStatus("weird") != "" {
		t.Fatal("task status mapping")
	}
}

func TestClaudeSessionInterruptKeepsProcess(t *testing.T) {
	bin := writeClaudeSessionWrapper(t)
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	t.Cleanup(func() { cl.CloseSession("se-int") })
	allow := func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}
	req := TurnRequest{SessionID: "se-int", Cwd: t.TempDir(), Prompt: "hang", AskPermission: allow, Background: &recordingReporter{}}
	ctx, cancel := context.WithCancel(context.Background())
	sink := newRecordingSink()
	go func() {
		for {
			sink.mu.Lock()
			started := sink.assistant != ""
			sink.mu.Unlock()
			if started {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	res, err := cl.RunTurn(ctx, req, sink)
	if err != context.Canceled {
		t.Fatalf("an aborted turn must report cancellation, got %v", err)
	}
	cl.sessions.mu.Lock()
	sess := cl.sessions.bySession["se-int"]
	cl.sessions.mu.Unlock()
	if sess == nil {
		t.Fatal("an interrupted turn must keep the Claude process alive")
	}
	req.Prompt = "next"
	req.Resume = res.Persistence
	res2, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil || !strings.HasPrefix(res2.LastText, "turn 2 pid ") {
		t.Fatalf("turn after interrupt: %q %v", res2.LastText, err)
	}
}

// A kept process goes on as long as what plugins ask of the launch holds for it.
func TestClaudeSessionStartsAgainForAnotherLaunch(t *testing.T) {
	c := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: writeClaudeSessionWrapper(t)})
	base := TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", LaunchEnv: map[string]string{"FIRST_ONLY": "1", "REGION": "eu"},
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return "", context.Canceled
		}}
	t.Cleanup(func() { c.CloseSession("a") })
	var last *claudeSession
	for _, step := range []struct {
		name  string
		env   map[string]string
		wrap  []string
		fresh bool
	}{
		{"first launch", base.LaunchEnv, nil, true},
		{"without what only the first launch had", map[string]string{"REGION": "eu"}, nil, false},
		{"another value", map[string]string{"REGION": "us"}, nil, true},
		{"a new variable", map[string]string{"REGION": "us", "TOKEN": "x"}, nil, true},
		{"a wrapper", map[string]string{"REGION": "us", "TOKEN": "x"}, []string{"/usr/bin/env"}, true},
		{"the same wrapper", map[string]string{"REGION": "us", "TOKEN": "x"}, []string{"/usr/bin/env"}, false},
	} {
		req := base
		req.LaunchEnv, req.Wrap = step.env, step.wrap
		if last != nil {
			req.Resume = &protocol.SessionPersistenceHandle{ProviderSessionID: "sess-live"}
		}
		if _, err := c.RunTurn(t.Context(), req, newRecordingSink()); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		c.sessions.mu.Lock()
		cur := c.sessions.bySession["a"]
		c.sessions.mu.Unlock()
		if cur == nil || (cur != last) != step.fresh {
			t.Errorf("%s: new process = %v, want %v", step.name, cur != last, step.fresh)
		}
		last = cur
	}
}

// A process goes once it was quiet for the time its last turn asked for, and stays when that turn asked for it.
func TestClaudeSessionIdleRelease(t *testing.T) {
	for name, tc := range map[string]struct {
		after    time.Duration
		released bool
	}{
		"soon":    {time.Millisecond, true},
		"never":   {-1, false},
		"default": {0, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := &claudeSession{provider: NewClaudeProvider(protocol.ProviderUserConf{}), stdin: nopWriteCloser{&lockedBuffer{}}, cancel: func() {}, exited: make(chan struct{})}
			close(s.exited)
			s.lastReq.IdleRelease = tc.after
			s.mu.Lock()
			s.armIdleLocked()
			armed := s.idleTimer != nil
			s.mu.Unlock()
			if armed == (tc.after < 0) {
				t.Fatalf("timer armed: %t", armed)
			}
			released := func() bool {
				s.mu.Lock()
				defer s.mu.Unlock()
				return s.closing
			}
			for end := time.Now().Add(5 * time.Second); tc.released && !released() && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
			if released() != tc.released {
				t.Fatalf("released: %t", released())
			}
			s.mu.Lock()
			if s.idleTimer != nil {
				s.idleTimer.Stop()
			}
			s.mu.Unlock()
		})
	}
}

func TestClaudeSessionTurnOnExitedProcessIsRefusedAndRetried(t *testing.T) {
	bin := writeClaudeSessionWrapper(t)
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	t.Cleanup(func() { cl.CloseSession("se-gone") })
	allow := func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}
	req := TurnRequest{SessionID: "se-gone", Cwd: t.TempDir(), Prompt: "first", AskPermission: allow, Background: &recordingReporter{}}
	sess, err := cl.acquireSession(bin, nil, req)
	if err != nil {
		t.Fatal(err)
	}
	// The process exits after the turn acquired the session but before the turn starts on it.
	sess.close()
	select {
	case <-sess.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("closed session did not exit")
	}
	done := make(chan error, 1)
	go func() {
		_, err := sess.runTurn(context.Background(), req, newRecordingSink())
		done <- err
	}()
	select {
	case err := <-done:
		if err != errClaudeSessionGone {
			t.Fatalf("a turn on an exited session must be refused, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a turn on an exited session hung")
	}

	// An idle release racing a new turn: the released session refuses it and RunTurn starts a fresh process.
	res, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	cl.sessions.mu.Lock()
	live := cl.sessions.bySession["se-gone"]
	cl.sessions.mu.Unlock()
	// The fake harness leaves a background shell from turn 1; pretend it finished so the session is idle.
	live.mu.Lock()
	live.liveTasks = nil
	live.mu.Unlock()
	live.idleCheck()
	req.Resume = res.Persistence
	req.Prompt = "after idle"
	res2, err := cl.RunTurn(context.Background(), req, newRecordingSink())
	if err != nil || !strings.HasPrefix(res2.LastText, "turn 1 pid ") {
		t.Fatalf("turn after idle release must run on a new process: %q %v", res2.LastText, err)
	}
	if res2.LastText == res.LastText {
		t.Fatalf("idle release must drop the old process: %q", res2.LastText)
	}
}

func TestClaudeBackgroundSubagentsAreMarkedAndNeverLeftRunning(t *testing.T) {
	r := &recordingReporter{}
	s := &claudeSession{
		reporter:      r,
		taskTools:     make(map[string]string),
		bgChanged:     make(chan struct{}),
		subagentTasks: make(map[string]string),
		subagents:     make(map[string]*claudeSubagentState),
	}
	started := func(task, kind string, flag map[string]any) {
		ev := map[string]any{"type": "system", "subtype": "task_started", "task_id": task, "tool_use_id": "use-" + task, "task_type": kind}
		for k, v := range flag {
			ev[k] = v
		}
		s.handle(ev)
	}
	list := func(ids ...string) {
		tasks := []any{}
		for _, id := range ids {
			tasks = append(tasks, map[string]any{"task_id": id, "task_type": "local_agent"})
		}
		s.handle(map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": tasks})
	}
	state := func(task string) (background bool, status protocol.ProviderSubagentStatus) {
		for _, ev := range r.snapshotSubagents() {
			if ev.ID == "use-"+task && ev.Type == SubagentUpsert {
				background = background || ev.Background
				if ev.Status != "" {
					status = ev.Status
				}
			}
		}
		return background, status
	}

	started("flagged", "local_agent", map[string]any{"is_backgrounded": true})
	started("front", "local_agent", map[string]any{"is_backgrounded": false})
	started("moved", "local_agent", map[string]any{"is_backgrounded": false})
	s.handle(map[string]any{"type": "system", "subtype": "task_updated", "task_id": "moved", "patch": map[string]any{"is_backgrounded": true}})
	started("flow", "local_workflow", nil)
	list("flagged", "moved", "flow", "early")
	started("early", "local_workflow", nil)
	for task, want := range map[string]bool{"flagged": true, "front": false, "moved": true, "flow": true, "early": true} {
		if bg, status := state(task); bg != want || status != protocol.ProviderSubagentRunning {
			t.Fatalf("%s: background %v, status %q", task, bg, status)
		}
	}

	// One ends properly; the others only leave the list.
	s.handle(map[string]any{"type": "system", "subtype": "task_notification", "task_id": "flagged", "status": "completed"})
	list("early")
	for task, want := range map[string]protocol.ProviderSubagentStatus{"flagged": protocol.ProviderSubagentCompleted, "moved": protocol.ProviderSubagentCanceled, "flow": protocol.ProviderSubagentCanceled, "early": protocol.ProviderSubagentRunning, "front": protocol.ProviderSubagentRunning} {
		if _, status := state(task); status != want {
			t.Fatalf("%s: status %q, want %q", task, status, want)
		}
	}
}

func TestClaudeModelName(t *testing.T) {
	for model, want := range map[string]string{
		"claude-haiku-4-5-20251001": "Haiku 4.5",
		"claude-opus-5-6":           "Opus 5.6",
		"claude-sonnet-5":           "Sonnet 5",
		"claude-sonnet-5-20260301":  "Sonnet 5",
		"claude-opus-next":          "claude-opus-next",
		"opus":                      "opus",
		"glm-5":                     "glm-5",
	} {
		if got := claudeModelName(model); got != want {
			t.Errorf("%s is called %q, want %q", model, got, want)
		}
	}
}

// A subagent's Task call names the subagent that it starts, so its row opens that one's transcript, and that one says who started it.
func TestSubagentStartedByASubagent(t *testing.T) {
	s := &claudeSession{subagents: map[string]*claudeSubagentState{}, parentInputs: map[string]map[string]any{}, parentAgents: map[string]string{}}
	frame := func(block map[string]any) map[string]any {
		return map[string]any{"message": map[string]any{"content": []any{block}}}
	}
	for _, step := range []struct {
		typ   string
		block map[string]any
	}{
		{"assistant", map[string]any{"type": "tool_use", "id": "inner", "name": "Task", "input": map[string]any{"description": "Read the store", "subagent_type": "Explore"}}},
		{"user", map[string]any{"type": "tool_result", "tool_use_id": "inner", "content": "done"}},
	} {
		events := s.handleSidechain("outer", step.typ, frame(step.block))
		if last := events[len(events)-1]; last.Item == nil || last.Item.Detail == nil || last.Item.Detail.SubAgentID != "inner" {
			t.Errorf("%s: the call does not name its subagent: %+v", step.typ, last.Item)
		}
	}
	first := s.handleSidechain("inner", "assistant", frame(map[string]any{"type": "text", "text": "reading"}))[0]
	if first.ID != "inner" || first.ParentSubagentID != "outer" || first.Title != "Explore" || first.Description != "Read the store" {
		t.Errorf("the inner subagent is %+v", first)
	}
}

func TestSubagentModelFollowsItsAnswers(t *testing.T) {
	s := &claudeSession{subagents: map[string]*claudeSubagentState{}, parentInputs: map[string]map[string]any{"t": {"subagent_type": "Explore", "model": "opus"}}}
	models := func(model, typ string) []string {
		var out []string
		for _, ev := range s.handleSidechain("t", typ, map[string]any{"message": map[string]any{"model": model}}) {
			if ev.Subtitle != "" {
				out = append(out, ev.Subtitle)
			}
		}
		return out
	}
	for i, step := range []struct {
		model, typ string
		want       []string
	}{
		{"", "user", nil},
		{"claude-opus-5-6", "assistant", []string{"Opus 5.6"}},
		{"claude-opus-5-6", "assistant", nil},
		{"<synthetic>", "assistant", nil},
		{"claude-sonnet-5", "assistant", []string{"Sonnet 5"}},
	} {
		if got := models(step.model, step.typ); !slices.Equal(got, step.want) {
			t.Errorf("step %d reports %q, want %q", i, got, step.want)
		}
	}
}

// Claude waits for the answer to every request it makes, and says when it no longer needs one.
func TestClaudeRequestsAreAnsweredOrWithdrawn(t *testing.T) {
	const done = `echo '{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]},"session_id":"s"}'
echo '{"type":"result","subtype":"success","session_id":"s"}'
while read -r line; do :; done
`
	for _, tc := range []struct{ name, body string }{
		{"a question of an MCP server", `echo '{"type":"control_request","request_id":"e1","request":{"subtype":"elicitation","mcp_server_name":"m","message":"Which one?"}}'
await '"action":"decline"'
`},
		{"a request Kaji does not know", `echo '{"type":"control_request","request_id":"u1","request":{"subtype":"from_a_later_version"}}'
await '"subtype":"error"'
`},
		{"a withdrawn permission", `echo '{"type":"control_request","request_id":"p1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}'
while [ ! -e "$ASKED" ]; do sleep 0.05; done
echo '{"type":"control_cancel_request","request_id":"p1"}'
while [ ! -e "$ASKED.over" ]; do sleep 0.05; done
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: scriptedAgent(t, "await '\"user\"'\n"+tc.body+done)})
			t.Cleanup(func() { cl.CloseSession("se-1") })
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			asked := filepath.Join(t.TempDir(), "asked")
			res, err := cl.RunTurn(ctx, TurnRequest{SessionID: "se-1", Cwd: t.TempDir(), Prompt: "hi", Env: map[string]string{"ASKED": asked},
				AskPermission: func(ctx context.Context, _ protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
					_ = os.WriteFile(asked, nil, 0o600)
					<-ctx.Done()
					_ = os.WriteFile(asked+".over", nil, 0o600)
					return protocol.PermissionDeny, ctx.Err()
				}}, newRecordingSink())
			if err != nil || res.LastText != "done" {
				t.Fatalf("text = %q, err = %v", res.LastText, err)
			}
		})
	}
}
