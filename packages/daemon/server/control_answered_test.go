//go:build !js

package server

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// compileProvider asks for a permission when its prompt says so, and then works until the test ends.
type compileProvider struct{ *providers.MockProvider }

func (p compileProvider) RunTurn(ctx context.Context, req providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	if req.Prompt == "asks" {
		if _, err := req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{ToolName: "Bash", Command: "git push origin main --force"}); err != nil {
			return providers.TurnResult{}, err
		}
	}
	<-ctx.Done()
	return providers.TurnResult{}, ctx.Err()
}

// An approval that a session said it needs leaves the digest with the answer, also while the turn goes on for long and the session has not read the reply yet.
func TestAnAnsweredApprovalLeavesTheDigest(t *testing.T) {
	host, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{compileProvider{providers.NewMockProvider()}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	center, cl, _ := startControlCenter(t, "[session.question]")
	addControlHost(t, center, cl, "alpha", host)

	waits := func(id string) (needs []protocol.ControlNeed) {
		for _, n := range center.control.digest(t.Context()).NeedsInput {
			if n.Session.ID == id {
				needs = n.Needs
			}
		}
		return needs
	}
	eventually := func(t *testing.T, what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s did not happen", what)
			}
		}
	}
	for _, c := range []struct {
		name, prompt string
		open         int
		answer       func(protocol.SessionSnapshot) error
	}{
		{"a queued reply", "works", 1, func(a protocol.SessionSnapshot) error {
			_, err := host.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: a.ID, Text: "Approved"})
			return err
		}},
		{"an allowed request", "asks", 2, func(a protocol.SessionSnapshot) error {
			return host.sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: a.ID, PermissionID: a.PendingPermissions[0].ID, Decision: protocol.PermissionAllowOnce})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			id := dispatch(t, host, c.prompt, protocol.ProvenanceCLI)
			eventually(t, "the turn", func() bool {
				a, _ := host.sessions.Get(id)
				return a.Status == protocol.SessionStatusRunning && len(a.PendingPermissions) == c.open-1
			})
			if _, err := host.sessions.ReportProgress(protocol.SessionProgressReport{SessionID: id, Phase: protocol.PhaseTesting, Activity: "Compiling", Needs: []protocol.SessionNeed{{Kind: protocol.NeedApproval, Text: "May I push?"}}}); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the wait in the digest", func() bool { return len(waits(id)) == c.open })
			a, _ := host.sessions.Get(id)
			if err := c.answer(a); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the end of the wait in the digest", func() bool { return len(waits(id)) == 0 })
			a, _ = host.sessions.Get(id)
			if state := protocol.SessionHookState(a); state != protocol.HookStateRunning || a.Progress == nil || a.Progress.Activity != "Compiling" {
				t.Errorf("state %s, progress %+v", state, a.Progress)
			}
			if want := map[bool]int{true: 1}[c.prompt == "works"]; len(a.QueuedMessages) != want {
				t.Errorf("%d queued messages, want %d", len(a.QueuedMessages), want)
			}
		})
	}
}
