//go:build !js

package session

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// loginProvider leaves a sign-in running at the end of a turn whose prompt is "sign in", and replies with what follows "say:".
type loginProvider struct{ recordingProvider }

func (p *loginProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if req.Prompt == "sign in" {
		req.Background.OnBackgroundWork([]providers.BackgroundWorkInput{{ID: "b1", Kind: protocol.BackgroundWorkKindShell, Command: "gh auth login", CanStop: true}})
	}
	if text, ok := strings.CutPrefix(req.Prompt, "say:"); ok {
		sink.OnAssistantDelta(text)
		return providers.TurnResult{}, nil
	}
	return p.recordingProvider.RunTurn(ctx, req, sink)
}

func runToEnd(t *testing.T, m *Manager, sessionID, prompt string) protocol.SessionSnapshot {
	t.Helper()
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: prompt}); err != nil {
		t.Fatal(err)
	}
	res, err := m.WaitForWork(t.Context(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return res.Session
}

// What a program of an agent saves in KAJI_STATE_DIR is there in the next turn, in another session of the workspace and after a restart, and goes only with the last session.
func TestStateDirStaysWithTheWorkspace(t *testing.T) {
	p := &loginProvider{recordingProvider{id: "alpha"}}
	mgr, st := newRewindTestManager(t, p)
	root := filepath.Join(t.TempDir(), "workspace-state")
	mgr.SetStateDir(root)
	create := func(m *Manager, workspaceID string) string {
		t.Helper()
		ag, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), WorkspaceID: workspaceID, Config: protocol.SessionConfig{Provider: "alpha"}})
		if err != nil {
			t.Fatal(err)
		}
		return ag.ID
	}
	dirOf := func(m *Manager, sessionID string) string {
		t.Helper()
		runToEnd(t, m, sessionID, "hello")
		turn := p.lastTurn()
		dir := turn.Env[EnvStateDir]
		if !slices.Contains(turn.ExtraDirs, dir) || !strings.Contains(turn.SystemPrompt, EnvStateDir) {
			t.Fatalf("the agent is not told of %q: folders %v", dir, turn.ExtraDirs)
		}
		return dir
	}
	first := create(mgr, "ws-1")
	dir := dirOf(mgr, first)
	if dir != filepath.Join(root, "ws-1") {
		t.Fatalf("state folder = %q", dir)
	}
	if fi, err := os.Stat(dir); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
		t.Fatalf("state folder: %v, %v", fi, err)
	}
	token := filepath.Join(dir, "gh", "hosts.yml")
	if err := os.MkdirAll(filepath.Dir(token), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("signed in"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := create(mgr, "ws-1")
	if again, other := dirOf(mgr, first), dirOf(mgr, second); again != dir || other != dir {
		t.Fatalf("the next turn has %q and another session %q, want %q", again, other, dir)
	}
	if other := dirOf(mgr, create(mgr, "ws-2")); other == dir {
		t.Fatal("two workspaces share their sign-ins")
	}

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	after, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	after.SetStateDir(root)
	if got := dirOf(after, first); got != dir {
		t.Fatalf("after a restart the state folder is %q, want %q", got, dir)
	}
	if _, err := after.Archive(second, true); err != nil {
		t.Fatal(err)
	}
	if err := after.Delete(first); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(token); string(b) != "signed in" {
		t.Fatalf("an archived session lost its sign-in: %v", err)
	}
	if err := after.Delete(second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the sign-in outlived its workspace: %v", err)
	}
}

// A workspace ID is no path.
func TestStateDirStaysInItsFolder(t *testing.T) {
	m := &Manager{stateDir: t.TempDir()}
	for _, id := range []string{"..", ".", "../other", "a/b", ""} {
		if dir := m.stateDirPath(id, ""); dir != "" {
			t.Errorf("%q: %q", id, dir)
		}
	}
}

// A sign-in that a restart of the daemon ends is told once, with the next prompt.
func TestEndedWorkIsToldAfterARestart(t *testing.T) {
	p := &loginProvider{recordingProvider{id: "alpha"}}
	mgr, st := newRewindTestManager(t, p)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}, Prompt: "sign in"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WaitForWork(t.Context(), ag.ID); err != nil {
		t.Fatal(err)
	}
	if s, _ := mgr.Get(ag.ID); protocol.SessionHookState(s) != protocol.HookStateWaiting {
		t.Fatalf("beside its sign-in the session is %s", protocol.SessionHookState(s))
	}

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	after, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := after.Get(ag.ID); !slices.Equal(s.EndedWork, []string{"gh auth login"}) || len(s.BackgroundWork) != 0 {
		t.Fatalf("after the restart: ended %v, running %v", s.EndedWork, s.BackgroundWork)
	}
	runToEnd(t, after, ag.ID, "/status")
	if got := p.lastTurn().Prompt; got != "/status" {
		t.Fatalf("a command of the agent became %q", got)
	}
	runToEnd(t, after, ag.ID, "go on")
	if got := p.lastTurn().Prompt; !strings.Contains(got, "- gh auth login") || !strings.HasSuffix(got, "go on") {
		t.Fatalf("prompt = %q", got)
	}
	runToEnd(t, after, ag.ID, "and now")
	if got := p.lastTurn().Prompt; got != "and now" {
		t.Fatalf("told twice: %q", got)
	}
}

// A device sign-in at the end of a reply is something the session needs, whoever started it, and not a finished task.
func TestDeviceApprovalAtTheEndIsANeed(t *testing.T) {
	p := &loginProvider{recordingProvider{id: "alpha"}}
	mgr, _ := newRewindTestManager(t, p)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	runToEnd(t, mgr, ag.ID, "say:The command waits. Open https://github.com/login/device and enter the code 7F3A-91BC.")
	la, err := mgr.liveSession(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	mgr.NoteTrailingAsk(ag.ID, la.lastTurnID)
	s, _ := mgr.Get(ag.ID)
	if code := s.Progress.PendingCode(); code != "7F3A-91BC" {
		t.Fatalf("progress = %+v", s.Progress)
	}
	if state := protocol.SessionHookState(s); state != protocol.HookStateBlocked {
		t.Fatalf("state = %s", state)
	}
}
