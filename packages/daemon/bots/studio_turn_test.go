//go:build !js

package bots

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// newStudioTurnRun is an assignment at work whose employees answer with reply.
func newStudioTurnRun(t *testing.T, reply func(ctx context.Context, prompt string) string) studioRun {
	t.Helper()
	f := newGroupFixture(t, reply)
	bot, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: "Ada", Provider: "grouptest"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := f.store.SaveWorkspace(protocol.Workspace{ID: "ws-studio", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	item, err := f.store.SaveBotItem(protocol.BotItem{ID: "studio-1", BotID: bot.ID, WorkspaceID: ws.ID, Title: "Login", Status: protocol.BotItemInProgress, Source: "studio", Studio: &protocol.StudioMission{Room: "engineering", Phase: "building"}})
	if err != nil {
		t.Fatal(err)
	}
	return studioRun{ctx: t.Context(), s: f.svc, ws: ws, bot: bot, item: item}
}

func TestStudioTurnReturnsTheReportOfALongSession(t *testing.T) {
	run := newStudioTurnRun(t, func(context.Context, string) string { return "the login page works" })
	employee, err := run.create("Engineer", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for range 250 {
		if _, err := run.s.deps.Store.AppendTimelineRow(employee.ID, 1, protocol.TimelineItem{Type: protocol.TimelineNotification, Text: "work"}); err != nil {
			t.Fatal(err)
		}
	}
	if report, err := run.turn(employee.ID, "Build the login page."); err != nil || report != "the login page works" {
		t.Fatalf("report = %q, %v", report, err)
	}
}

func TestStudioTurnThatRunsOutOfTimeCounts(t *testing.T) {
	run := newStudioTurnRun(t, func(ctx context.Context, _ string) string {
		<-ctx.Done()
		return ""
	})
	employee, err := run.create("Engineer", "", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	run.ctx = ctx
	if _, err := run.turn(employee.ID, "Build the login page."); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the turn ended with %v", err)
	}
	m := run.item.Studio
	if m.TurnsUsed() != 1 || !m.Charges[0].Failed || m.Charges[0].SessionID != employee.ID {
		t.Errorf("the turn is not among the charges: %+v", m.Charges)
	}
	if m.MaxTurns = 1; !m.BudgetReached() {
		t.Error("a turn ceiling of 1 is not reached")
	}
}
