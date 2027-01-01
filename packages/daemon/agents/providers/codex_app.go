//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/tidwall/gjson"

	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
)

// codexApp is one `codex app-server`. It serves one turn, and stays after it only while commands of the turn still run in it, such as a sign-in that waits for somebody to confirm it. Codex lets only one process write to a thread, so the next turn of the session runs in the one that stayed.
// Note: see .agents/notes/implemented/bug-fix/2027-01-01-a-sign-in-outlives-the-turn.md.
type codexApp struct {
	sessionID string
	// key and launchEnv are what it was started with and its thread is set to, see fits.
	key       string
	launchEnv map[string]string
	cmd       *exec.Cmd
	stdin     io.Closer
	conn      *stdiorpc.Conn
	stderr    lockedBuffer
	// hooks are the tool hooks that it was started with.
	hooks map[string]any
	// followTurn ties the process to the context of the turn that started it, until it is called.
	followTurn func() bool
	endProc    context.CancelFunc
	wait       func() error
	// cleanup deletes what only this process reads.
	cleanup func()
	gone    chan struct{} // closed once the process is reaped

	// inTurn is set while a turn runs in it.
	inTurn atomic.Bool
	mu     sync.Mutex
	// threadID is the thread it has open.
	threadID string
	// turn handles what the process sends, nil between turns.
	turn func(*stdiorpc.Request)
	// commands are those of the thread that have not ended, by item.
	commands map[string]*leftCommand
	// kept is set once it outlived a turn, and closing once it has to end.
	kept, closing bool
	finished      sync.Once
}

// codexApps are the app-servers that outlived their turn, by session, and codexLeft their commands. They belong to no provider value, as one that a changed configuration replaces still has the thread open.
var (
	codexApps struct {
		mu        sync.Mutex
		bySession map[string]*codexApp
	}
	codexLeft leftRunning
)

// startCodexApp starts an app-server for a turn of req. fallback reports that `codex exec` may do better.
func startCodexApp(ctx context.Context, bin string, prefix []string, req TurnRequest, sink EventSink, compacts bool) (a *codexApp, fallback bool, err error) {
	args := append(slices.Clone(prefix), "app-server")
	a = &codexApp{sessionID: req.SessionID, key: codexAppKey(bin, prefix, req), launchEnv: req.LaunchEnv, cleanup: func() {}, gone: make(chan struct{}), commands: make(map[string]*leftCommand)}
	if !compacts {
		if a.hooks, a.cleanup, err = codexHooks(req, sink); err != nil {
			return nil, false, err
		}
		args = append(args, codexHookFlags(a.hooks)...)
	}
	// It outlives ctx when commands of the turn go on, as it holds them.
	procCtx, endProc := context.WithCancel(context.WithoutCancel(ctx))
	a.followTurn = context.AfterFunc(ctx, endProc)
	cmd, end := harnessCommand(procCtx, bin, args...)
	a.cmd, a.endProc = cmd, func() { end(); endProc() }
	defer func() {
		if err != nil {
			a.followTurn()
			a.endProc()
			a.cleanup()
			a = nil
		}
	}()
	cmd.Dir = req.Cwd
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return a, true, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return a, true, err
	}
	cmd.Stderr = &a.stderr
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return a, true, err
	}
	trackHarness(cmd, req.SessionID)
	a.stdin = stdin
	a.wait = sync.OnceValue(func() error { return waitHarness(cmd) })
	a.inTurn.Store(true)
	a.conn = stdiorpc.New(stdin, stdout, stdiorpc.Options{Name: "codex app-server", StringIDs: true, Handle: a.handle})
	return a, false, nil
}

// openedThread names the thread that it has open.
func (a *codexApp) openedThread(id string) {
	a.mu.Lock()
	a.threadID = id
	a.mu.Unlock()
}

func keptCodexApp(sessionID string) *codexApp {
	codexApps.mu.Lock()
	defer codexApps.mu.Unlock()
	return codexApps.bySession[sessionID]
}

// codexAppKey fingerprints what a turn cannot change in a running app-server: its command line and environment, and the settings of its thread. A turn names its model and effort itself, but it cannot take back one that an earlier turn named.
func codexAppKey(bin string, prefix []string, req TurnRequest) string {
	key, _ := jsonv2.Marshal([]any{
		bin, prefix, req.Cwd, req.Launch.Env, req.Launch.ShimDir, req.Launch.PathDirs, req.Env, req.Wrap, req.heldMode(), codexThreadConfig(req), codexMcpConfig(req.McpServers), req.SystemPrompt,
		req.ToolHooks.Hooks, req.ToolHooks.CLI, optionString(req.Options, "service_tier"), req.Model == "", req.ThinkingOption == "",
	}, jsonv2.Deterministic(true))
	return string(key)
}

// endCodexAppUnlessFits ends the app-server that the session left running when the turn cannot run in it, and returns once it is gone. Its commands end with it, which the prompt then says.
func endCodexAppUnlessFits(ctx context.Context, key string, req TurnRequest) {
	if a := keptCodexApp(req.SessionID); a != nil && !req.TextOnly && !a.inTurn.Load() && !a.fits(key, req) {
		a.close()
		a.awaitGone(ctx)
	}
}

func (a *codexApp) fits(key string, req TurnRequest) bool {
	if a.key != key {
		return false
	}
	// A variable that plugins set for the first launch only is gone from the next turn, which is no reason to start again.
	for k, v := range req.LaunchEnv {
		if had, ok := a.launchEnv[k]; !ok || had != v {
			return false
		}
	}
	return a.hasThread(req)
}

func (a *codexApp) hasThread(req TurnRequest) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return req.Resume != nil && a.threadID != "" && codexThreadID(req.Resume.ProviderSessionID) == a.threadID
}

// takeCodexApp returns the app-server that the session left running for its next turn, nil when it needs a new one.
func takeCodexApp(ctx context.Context, req TurnRequest) *codexApp {
	a := keptCodexApp(req.SessionID)
	if a == nil || req.TextOnly {
		return nil
	}
	has := a.hasThread(req)
	a.mu.Lock()
	if has && !a.closing && !a.drained() && a.inTurn.CompareAndSwap(false, true) {
		a.mu.Unlock()
		// None of its commands can be stopped for now, as that would end the turn.
		codexLeft.refresh(req.SessionID)
		return a
	}
	a.mu.Unlock()
	a.close()
	a.awaitGone(ctx)
	return nil
}

func (a *codexApp) drained() bool {
	select {
	case <-a.conn.Drained():
		return true
	default:
		return false
	}
}

func (a *codexApp) awaitGone(ctx context.Context) {
	select {
	case <-a.gone:
	case <-ctx.Done():
	}
}

// close has the process end by itself, as Codex then ends its commands, and kills it after a grace period. It returns without waiting.
func (a *codexApp) close() {
	a.mu.Lock()
	a.closing = true
	a.mu.Unlock()
	_ = a.stdin.Close()
	a.endProc()
}

// finish ends the process, at once with kill, and returns once it is gone.
func (a *codexApp) finish(kill bool) {
	a.finished.Do(func() {
		_ = a.stdin.Close()
		if kill {
			_ = a.cmd.Process.Kill()
		} else {
			a.endProc()
		}
		_ = a.wait()
		a.endProc()
		untrackHarness(a.cmd)
		a.cleanup()
		a.mu.Lock()
		rest := slices.Collect(maps.Values(a.commands))
		clear(a.commands)
		a.mu.Unlock()
		for _, c := range rest {
			codexLeft.ended(a.sessionID, c, "ended with its Codex process before it was finished", "")
		}
		codexApps.mu.Lock()
		if codexApps.bySession[a.sessionID] == a {
			delete(codexApps.bySession, a.sessionID)
		}
		codexApps.mu.Unlock()
		close(a.gone)
	})
}

// handle gets everything that the process sends, in order.
func (a *codexApp) handle(r *stdiorpc.Request) {
	if r.Notif && a.noteCommand(r) {
		return
	}
	a.mu.Lock()
	turn := a.turn
	a.mu.Unlock()
	switch {
	case turn != nil:
		turn(r)
	case !r.Notif:
		_ = r.Reply(nil, errors.New("no turn is running"))
	}
}

// noteCommand keeps track of the commands that run, and reports whether r was only about one from an earlier turn.
func (a *codexApp) noteCommand(r *stdiorpc.Request) bool {
	started := r.Method == "item/started"
	if !started && r.Method != "item/completed" {
		return false
	}
	item := gjson.GetBytes(r.Params, "item")
	id := item.Get("id").String()
	if id == "" || !strings.EqualFold(item.Get("type").String(), "commandExecution") {
		return false
	}
	thread := gjson.GetBytes(r.Params, "threadId").String()
	a.mu.Lock()
	if thread != "" && a.threadID != "" && thread != a.threadID {
		a.mu.Unlock()
		return false
	}
	if started {
		a.commands[id] = &leftCommand{id: id, command: codexScript(item.Get("command").String()), end: a.close, process: a, busy: a.inTurn.Load}
		a.mu.Unlock()
		return false
	}
	c := a.commands[id]
	delete(a.commands, id)
	if c == nil || !c.kept {
		a.mu.Unlock()
		return false
	}
	over := len(a.commands) == 0 && !a.inTurn.Load()
	// From here on no turn takes it.
	a.closing = a.closing || over
	a.mu.Unlock()
	how := "ended"
	if code := item.Get("exitCode"); code.Type == gjson.Number {
		how = fmt.Sprintf("exit code %d", code.Int())
	}
	codexLeft.ended(a.sessionID, c, how, item.Get("aggregatedOutput").String())
	if over {
		a.close()
	}
	return true
}

// beginTurn has turn handle what the process sends.
func (a *codexApp) beginTurn(turn func(*stdiorpc.Request)) {
	a.mu.Lock()
	a.turn = turn
	a.mu.Unlock()
}

// leave ends the turn of req and keeps the process when commands still run in it. It reports false when the process has to end: nothing runs, nobody would hear of it, or the turn was stopped with a command of its own, which goes with it.
func (a *codexApp) leave(ctx context.Context, req TurnRequest) bool {
	a.mu.Lock()
	// A command that ends now waits for the lock, so it is taken over before it is taken away.
	defer a.mu.Unlock()
	if len(a.commands) == 0 || a.closing || a.drained() || !a.kept && (req.Background == nil || req.TextOnly) {
		return false
	}
	var own []*leftCommand
	for _, c := range a.commands {
		if !c.kept {
			own = append(own, c)
		}
	}
	if ctx.Err() != nil && len(own) > 0 || !a.kept && !a.followTurn() {
		return false
	}
	for _, c := range own {
		c.kept = true
	}
	a.turn = nil
	a.inTurn.Store(false)
	if !a.kept {
		a.kept = true
		codexApps.mu.Lock()
		if codexApps.bySession == nil {
			codexApps.bySession = make(map[string]*codexApp)
		}
		codexApps.bySession[a.sessionID] = a
		codexApps.mu.Unlock()
		go func() {
			<-a.conn.Drained()
			a.finish(false)
		}()
	}
	codexLeft.keep(a.sessionID, req.Background, own...)
	return true
}

// closeCodexSession ends what the session, or every one for "", left running. It waits a moment for it, as somebody may open the thread next.
func closeCodexSession(sessionID string) {
	codexApps.mu.Lock()
	var apps []*codexApp
	for id, a := range codexApps.bySession {
		if sessionID == "" || id == sessionID {
			apps = append(apps, a)
		}
	}
	codexApps.mu.Unlock()
	codexLeft.close(sessionID)
	ctx, cancel := context.WithTimeout(context.Background(), harnessExitGrace+time.Second)
	defer cancel()
	for _, a := range apps {
		a.close()
	}
	for _, a := range apps {
		a.awaitGone(ctx)
	}
}
