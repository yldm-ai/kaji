//go:build !js

package server

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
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

// An approval that a session said it needs ends with the answer, also while the turn goes on for long and the session has not read the reply yet.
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
			// What it only said while it works keeps nobody waiting; with an open request the digest has both.
			eventually(t, "the wait in the digest", func() bool { return len(waits(id)) == map[int]int{1: 0, 2: 2}[c.open] })
			a, _ := host.sessions.Get(id)
			if err := c.answer(a); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the end of the wait in the digest", func() bool { return len(waits(id)) == 0 })
			a, _ = host.sessions.Get(id)
			if a.Progress.NeedsSince() != nil {
				t.Errorf("needs %+v", a.Progress.Needs)
			}
			if state := protocol.SessionHookState(a); state != protocol.HookStateRunning || a.Progress == nil || a.Progress.Activity != "Compiling" {
				t.Errorf("state %s, progress %+v", state, a.Progress)
			}
			if want := map[bool]int{true: 1}[c.prompt == "works"]; len(a.QueuedMessages) != want {
				t.Errorf("%d queued messages, want %d", len(a.QueuedMessages), want)
			}
		})
	}
}

// A session stands in the digest as blocked by what it said it needs only once it came to rest with that open: not in a turn, not while a command that it left running goes on, and not when it is done.
func TestOnlyASessionAtRestWaitsInTheDigest(t *testing.T) {
	center, host, _, events := startAskingHost(t, false)
	wants := func(what, id, state string, waits bool) {
		t.Helper()
		var got string
		waitFor(t, 10*time.Second, what, func() bool {
			digest := center.control.digest(t.Context())
			in := func(list []protocol.ControlNeedsInput) bool {
				return slices.ContainsFunc(list, func(n protocol.ControlNeedsInput) bool { return n.Session.ID == id })
			}
			listed := in(digest.NeedsInput) || in(digest.Blocked)
			inbox := digest.Inbox != nil && slices.ContainsFunc(digest.Inbox.Items, func(i protocol.ControlInboxItem) bool { return i.SessionID == id })
			i := slices.IndexFunc(digest.Sessions, func(r protocol.ControlSessionReport) bool { return r.SessionID == id })
			if i < 0 {
				return false
			}
			r := digest.Sessions[i]
			got = fmt.Sprintf("%s listed=%v inbox=%v needs=%d", r.State, listed, inbox, len(r.Needs))
			return r.State == state && listed == waits && in(digest.NeedsInput) == (state == protocol.HookStateNeedsInput) && inbox == waits && (len(r.Needs) > 0) == waits
		})
		if t.Failed() {
			t.Fatal(got)
		}
	}
	report := func(id string, r protocol.SessionProgressReport) {
		t.Helper()
		r.SessionID = id
		if _, err := host.sessions.ReportProgress(r); err != nil {
			t.Fatal(err)
		}
	}
	ci := []protocol.SessionNeed{{Kind: protocol.NeedCredentials, Text: "An account that may start CI"}}

	id := dispatch(t, host, "form:Which bucket is the right one?", protocol.ProvenanceCLI)
	wants("an open question", id, protocol.HookStateNeedsInput, true)
	a, _ := host.sessions.Get(id)
	if err := host.sessions.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: id, QuestionID: a.PendingQuestions[0].ID, Approved: true, Answers: map[string]string{"Next": "Yes"}}); err != nil {
		t.Fatal(err)
	}
	wants("the end of the turn", id, protocol.HookStateDone, false)

	if err := host.sessions.SetDaemonBackgroundWork(session.DaemonBackgroundWork{SessionID: id, Namespace: "test", ID: "tests", Kind: "shell"}); err != nil {
		t.Fatal(err)
	}
	report(id, protocol.SessionProgressReport{Phase: protocol.PhaseTesting, Needs: ci})
	wants("a need while tests run", id, protocol.HookStateWaiting, false)
	// Somebody still hears of it at once.
	nextControlEvent(t, events, "the question", func(ev protocol.HookEvent) bool {
		return about(id)(ev) && ev.Type == protocol.HookSessionQuestion && ev.State != protocol.HookStateNeedsInput
	})
	host.sessions.RemoveDaemonBackgroundWork(id, "test", "tests")
	wants("the same need at rest", id, protocol.HookStateBlocked, true)

	report(id, protocol.SessionProgressReport{Phase: protocol.PhaseDone})
	wants("the report that it is done", id, protocol.HookStateDone, false)
	for range 2 {
		before, _ := host.sessions.Get(id)
		if _, err := host.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, SentFor: protocol.SentForDaemon, Text: "say:Merged, so this is finished.\n\nWhich part should I look at next?"}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 10*time.Second, "the turn about the news", func() bool {
			a, _ := host.sessions.Get(id)
			return a.Status == protocol.SessionStatusIdle && a.LastSequence >= before.LastSequence+2
		})
		time.Sleep(2 * eventHookIdleDelay)
		wants("news after it was done", id, protocol.HookStateDone, false)
	}
}
