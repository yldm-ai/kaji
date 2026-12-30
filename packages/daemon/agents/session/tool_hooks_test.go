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
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// askingProvider stands for an agent that runs no hooks: it asks before its tools and reports what they did. A prompt has a call on each line, "ask Shell: …" for one it asks about and "edit <file>" for one it reports.
type askingProvider struct {
	recordingProvider
	steers  bool
	answers []protocol.PermissionResponseRequest
	told    []string
}

func (p *askingProvider) SupportsSteering() bool { return p.steers }

func (p *askingProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	for line := range strings.Lines(req.Prompt) {
		line = strings.TrimSpace(line)
		if command, ok := strings.CutPrefix(line, "ask Shell: "); ok {
			resp, err := req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{ToolName: "Shell", Command: command})
			if err != nil {
				return providers.TurnResult{}, err
			}
			p.mu.Lock()
			p.answers = append(p.answers, resp)
			p.mu.Unlock()
		}
		if file, ok := strings.CutPrefix(line, "edit "); ok {
			detail := &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: file}
			sink.OnToolCallStart(file, "Change "+file, detail)
			sink.OnToolCallUpdate(file, protocol.ToolCallCompleted, detail)
			if p.steers {
				select {
				case text := <-req.SteerCh:
					p.mu.Lock()
					p.told = append(p.told, text)
					p.mu.Unlock()
				case <-time.After(10 * time.Second):
				}
			}
		}
	}
	return p.recordingProvider.RunTurn(ctx, req, sink)
}

func hookManager(t *testing.T, p *askingProvider, hooks ...protocol.ToolHook) *Manager {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the commands of the test are for a Unix shell")
	}
	mgr, _ := newRewindTestManager(t, p)
	mgr.SetToolHooks(func() providers.ToolHooks { return providers.ToolHooks{Hooks: hooks} })
	return mgr
}

func notices(t *testing.T, mgr *Manager, id string) []string {
	t.Helper()
	var out []string
	for _, r := range activeRows(t, mgr, id) {
		if r.Item.Type == protocol.TimelineNotification {
			out = append(out, r.Item.Text)
		}
	}
	return out
}

func TestCommandsRunBeforeToolsOfAnyAgent(t *testing.T) {
	p := &askingProvider{recordingProvider: recordingProvider{id: "asks"}}
	mgr := hookManager(t, p, protocol.ToolHook{ID: "b", When: protocol.ToolHookBefore, Tools: "Bash", Command: `case "$(cat)" in *"rm -rf"*) echo "nothing is removed here" >&2; exit 2;; esac`})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "asks"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "ask Shell: rm -rf build\nask Shell: make\nask Shell: make"}); err != nil {
		t.Fatal(err)
	}
	pending := func() []protocol.SessionPermissionRequest {
		snap, _ := mgr.Get(ag.ID)
		return snap.PendingPermissions
	}
	waitFor(t, "the question about make", func() bool { return len(pending()) == 1 })
	if got := pending()[0].Command; got != "make" {
		t.Fatalf("the user is asked about %q, which a command refused", got)
	}
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: pending()[0].ID, Decision: protocol.PermissionAllowAlways}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if len(p.answers) != 3 || p.answers[0].Decision != protocol.PermissionDeny || p.answers[0].Message != "nothing is removed here" {
		t.Fatalf("answers = %+v", p.answers)
	}
	// "Always" stays with Kaji: an agent that remembers it asks no more, and the commands would not run.
	if p.answers[1].Decision != protocol.PermissionAllowOnce || p.answers[2].Decision != protocol.PermissionAllowOnce {
		t.Fatalf("the agent may go on without asking: %+v", p.answers[1:])
	}
	if got := notices(t, mgr, ag.ID); !slices.Contains(got, "nothing is removed here") {
		t.Fatalf("the conversation says %q about the refused tool", got)
	}
}

func TestCommandsRunAfterToolsOfAnyAgent(t *testing.T) {
	for _, steers := range []bool{true, false} {
		p := &askingProvider{recordingProvider: recordingProvider{id: "asks"}, steers: steers}
		mgr := hookManager(t, p, protocol.ToolHook{ID: "a", When: protocol.ToolHookAfter, Tools: "Edit", Command: `echo "$KAJI_FILE" >> seen; echo "check $KAJI_FILE" >&2; exit 2`},
			protocol.ToolHook{ID: "c", When: protocol.ToolHookAfter, Tools: "Bash", Command: "echo shell >> seen"})
		ag := runTurns(t, mgr, "asks", "edit a.go")
		file := filepath.Join(ag.Cwd, "a.go")
		if steers {
			if len(p.told) != 1 || !strings.Contains(p.told[0], "check "+file) {
				t.Fatalf("the agent hears %q", p.told)
			}
		} else {
			waitFor(t, "the text of the command in the conversation", func() bool { return slices.Contains(notices(t, mgr, ag.ID), "check "+file) })
		}
		if b, _ := os.ReadFile(filepath.Join(ag.Cwd, "seen")); string(b) != file+"\n" {
			t.Fatalf("the commands saw %q, want only the file", b)
		}
	}
}

// A command that does not work is told and changes nothing.
func TestBrokenCommandsDoNotStopTools(t *testing.T) {
	p := &askingProvider{recordingProvider: recordingProvider{id: "asks"}}
	mgr := hookManager(t, p, protocol.ToolHook{ID: "b", When: protocol.ToolHookBefore, Command: "no-such-program-here"})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "asks", Mode: protocol.SessionModeAuto}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "ask Shell: ls"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if len(p.answers) != 1 || p.answers[0].Decision != protocol.PermissionAllowOnce {
		t.Fatalf("answers = %+v", p.answers)
	}
	if got := strings.Join(notices(t, mgr, ag.ID), "\n"); !strings.Contains(got, "no-such-program-here") {
		t.Fatalf("the conversation says %q", got)
	}
}
