//go:build !js

package mobile

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileGoalCheck gives a goal another check on the phone, where the sheet beside the conversation says how often the one before failed and what it printed.
func MobileGoalCheck(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Lexer", InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Explain the lexer"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	goal := func() *protocol.SessionGoal {
		s, err := cl.GetSession(ctx, res.Session.ID)
		if err != nil {
			t.Fatal(err)
		}
		return s.Goal
	}
	app := startPhoneOn(t, d, nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(core.IdiomPhone))
	app.WaitFor("id:tab-bar", 10*time.Second)
	if _, err := cl.SetSessionGoal(ctx, protocol.SessionGoalSetRequest{SessionID: res.Session.ID, Objective: "Make the lexer tests pass", Check: "echo lexer_test.go: want 3, got 2; exit 1"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(60*time.Second, func() bool { g := goal(); return g != nil && g.Status == protocol.GoalBlocked })
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:thread-beside", 10*time.Second)
	app.Press("id:thread-beside")
	app.WaitFor("id:goal-row >> text:/Check failed 3 times: echo/", 5*time.Second)
	const detail = "id:goal-row >> text:/\nlexer_test.go: want 3, got 2$/"
	app.WaitFor(detail, 3*time.Second)
	app.Settle()
	if h := app.Find(detail).Frame.Size.Height; h < 4*18 {
		t.Fatalf("the goal's status, check, note and output take at least 4 lines, got a height of %v", h)
	}
	app.Screenshot("mobile-goal/check-failed")

	app.Press("id:goal-change")
	app.WaitFor("id:goal-dialog", 5*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return strings.HasPrefix(app.Find("id:goal-check").Text, "echo ") })
	app.Settle()
	app.Screenshot("mobile-goal/form")
	app.Clear("id:goal-check")
	app.Type("id:goal-check", "true")
	app.Press("id:goal-start")
	app.WaitForGone("id:goal-dialog", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { g := goal(); return g.Check == "true" && g.CheckFailures == 0 && g.CheckOutput == "" })
}
