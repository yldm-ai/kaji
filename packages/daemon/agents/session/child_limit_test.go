//go:build !js

package session

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// limitedChild returns a parent and a child of it whose turn stopped at a usage limit that resets in an hour.
func limitedChild(t *testing.T) (mgr *Manager, sp *scriptedProvider, parentID, childID string) {
	t.Helper()
	mgr, sp, _ = newOrchestrationManager(t)
	parent, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: parent.ID, NotifyOnFinish: true, Config: protocol.SessionConfig{Provider: "scripted", Title: "Tests"}})
	if err != nil {
		t.Fatal(err)
	}
	sp.failWith(child.ID, &providers.UsageLimitError{Message: "You've hit your limit", ResetAt: time.Now().Add(time.Hour)})
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "write tests"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the notice about the limit", func() bool { return len(toolRows(t, mgr, parent.ID, "session_finished")) == 1 })
	if out := toolRows(t, mgr, parent.ID, "session_finished")[0].Item.Detail.Output; !strings.Contains(out, "usage limit and goes on by itself") {
		t.Fatalf("notice = %q", out)
	}
	if n := len(toolRows(t, mgr, parent.ID, "session_errored")); n != 0 {
		t.Fatalf("%d notices call the wait for the reset an error", n)
	}
	return mgr, sp, parent.ID, child.ID
}

// The parent of a child that stopped at its usage limit hears the result the child has after the reset.
func TestChildAtItsUsageLimitReportsItsRealEnd(t *testing.T) {
	mgr, sp, parentID, childID := limitedChild(t)
	sp.failWith(childID, nil)
	if _, err := mgr.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: childID, ResumeNow: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the result", func() bool { return len(toolRows(t, mgr, parentID, "session_finished")) == 2 })
	if out := toolRows(t, mgr, parentID, "session_finished")[1].Item.Detail.Output; !strings.Contains(out, "done: ") {
		t.Fatalf("result = %q", out)
	}
	waitFor(t, "the subscription to end", func() bool { return len(mgr.FinishSubscriptions(parentID)) == 0 })
	waitSettled(t, mgr, parentID)
}

// The parent hears it when somebody calls the wait off.
func TestChildWhoseWaitForTheResetIsCalledOffHasFailed(t *testing.T) {
	mgr, _, parentID, childID := limitedChild(t)
	mgr.StopWork(childID)
	waitFor(t, "the error", func() bool { return len(toolRows(t, mgr, parentID, "session_errored")) == 1 })
	waitFor(t, "the subscription to end", func() bool { return len(mgr.FinishSubscriptions(parentID)) == 0 })
	waitSettled(t, mgr, parentID)
}

// Calling the wait off and stopping the child both end it at the same moment, and the parent hears of it once.
func TestAnEndThatIsReportedTwiceAtOnceIsToldOnce(t *testing.T) {
	mgr, _, parentID, childID := limitedChild(t)
	child, _ := mgr.Get(childID)
	sub := mgr.subsForChild(childID)[0]
	var ends sync.WaitGroup
	for range 8 {
		ends.Go(func() {
			mgr.endSubscription(sub, child, finishNotice{reason: "was canceled", event: protocol.SessionNotificationErrored}, "")
		})
	}
	ends.Wait()
	waitFor(t, "the error", func() bool { return len(toolRows(t, mgr, parentID, "session_errored")) > 0 })
	waitSettled(t, mgr, parentID)
	if n := len(toolRows(t, mgr, parentID, "session_errored")); n != 1 {
		t.Errorf("the parent was told %d times", n)
	}
	if left := mgr.FinishSubscriptions(parentID); len(left) != 0 {
		t.Errorf("%d subscriptions are left", len(left))
	}
}
