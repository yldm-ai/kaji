//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCardsFitANarrowConversation gives the cards above the composer and a waiting message long texts and the width that is left beside an open tool, where nothing may be cut off.
func TestCardsFitANarrowConversation(t *testing.T) {
	const width = 230
	const long = "Read the orders of last night, compare them with the list of the warehouse and write down what is missing"
	const path = "apps/warehouse/internal/reports/last_night/missing_orders_by_customer_test.go"
	reset := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	session := protocol.SessionSnapshot{
		ID: "a", Provider: "demo", Title: long, Status: protocol.SessionStatusIdle,
		Limits:        &protocol.SessionLimits{Stop: &protocol.TurnLimit{StopID: "s", Kind: protocol.LimitCostCap, Measure: protocol.LimitMeasureUSD, Limit: 100, Used: 104.2}},
		UsageLimit:    &protocol.SessionUsageLimit{RunID: "r", ResetAt: &reset, AutoResume: true},
		MoveProposal:  &protocol.SessionMoveProposal{HostID: "h", HostName: "the-computer-of-the-warehouse", Mode: protocol.SessionMoveModeCopy, Reason: long},
		RuleProposals: []protocol.RuleProposal{{ID: "1", Text: long, Reason: long}},
		SkillProposal: &protocol.SkillProposal{ID: "1", Name: "compare-orders-with-the-warehouse", Description: long, Instructions: long, Reason: long},
	}
	cards := map[string]state.SlotCard{
		"command":     {Kind: state.SlotPermission, Permission: protocol.SessionPermissionRequest{ID: "p", SessionID: "a", ToolName: "mcp__warehouse__compare_orders", Title: long, Description: long, Command: "go test ./" + path + " -run TestMissingOrders", AlwaysRules: []protocol.PermissionRule{{}}}},
		"file":        {Kind: state.SlotPermission, Permission: protocol.SessionPermissionRequest{ID: "p", SessionID: "a", ToolName: "Edit", FilePath: path}},
		"question":    {Kind: state.SlotQuestion, Question: protocol.SessionQuestionRequest{ID: "q", SessionID: "a", Kind: "question", Title: long, Questions: []protocol.SessionQuestionItem{{Header: "Orders", Question: long, Options: []protocol.SessionQuestionOption{{Label: long, Description: long}, {Label: "No"}}}}}},
		"plan":        {Kind: state.SlotQuestion, Question: protocol.SessionQuestionRequest{ID: "q", SessionID: "a", Kind: "plan", Title: long, PlanText: "# " + long + "\n\n1. " + long}},
		"limit":       {Kind: state.SlotTurnLimit},
		"usage limit": {Kind: state.SlotUsageLimit},
		"compaction":  {Kind: state.SlotCompactHandoff},
		"move":        {Kind: state.SlotMoveProposal},
		"rule":        {Kind: state.SlotRuleProposal, Key: "rule:1"},
		"skill":       {Kind: state.SlotSkillProposal, Key: "skill:1"},
	}
	for name, card := range cards {
		t.Run(name, func(t *testing.T) {
			card.Session = session
			fits(t, width, session, func(cx *core.Scope, app *state.AppState) core.Node {
				return slotCardBody(cx, app, card, func() bool { return true })
			})
		})
	}
	t.Run("waiting message", func(t *testing.T) {
		waiting := []protocol.QueuedMessage{{ID: "m", Text: long, Attachments: []protocol.SessionAttachment{{Type: "uploaded_file", Name: path}}}}
		fits(t, width, session, func(cx *core.Scope, app *state.AppState) core.Node {
			return queueRow(cx, app, func() string { return "a" }, func() []protocol.QueuedMessage { return waiting }, func() protocol.QueuedMessage { return waiting[0] }, func() int { return 0 })
		})
	})
}

// TestNoticesFitANarrowWindow gives the notices under the header the width that the smallest window leaves them, where their buttons were cut off.
func TestNoticesFitANarrowWindow(t *testing.T) {
	w := protocol.Workspace{ID: "w", Cwd: "/repo", Archived: true, UntrustedSource: &protocol.UntrustedWorkspaceSource{Number: 4711, HeadRepository: "somebody-from-far-away/warehouse-orders"}}
	for name, notice := range map[string]func(*core.Scope, *state.AppState) core.Node{
		"archived":  archivedBanner,
		"untrusted": untrustedWorkspaceBanner,
		"setup":     setupBanner,
	} {
		t.Run(name, func(t *testing.T) {
			fits(t, 330, protocol.SessionSnapshot{ID: "a"}, func(cx *core.Scope, app *state.AppState) core.Node {
				app.Workspaces.Set([]protocol.Workspace{w})
				app.SelectedWorkspaceID.Set("w")
				return notice(cx, app)
			})
		})
	}
}

// fits fails the test when something in the node reaches over the edges of a window of the given width.
func fits(t *testing.T, width core.Points, session protocol.SessionSnapshot, node func(*core.Scope, *state.AppState) core.Node) {
	t.Helper()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		app.UseWorkbench()
		app.Sessions.Set([]protocol.SessionSnapshot{session})
		return core.View{TestID: "card", Children: []core.Node{dragdrop.Area{Children: []core.Node{node(cx, app)}}}}
	}, nsgotest.Size(width, 1600), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Settle()
	var walk func(v *nsgotest.View)
	walk = func(v *nsgotest.View) {
		// Code scrolls sideways.
		if v.Content.Width > v.Frame.Size.Width+1 {
			return
		}
		if f := v.WindowFrame(); f.Size.Width > 0 && f.Size.Height > 0 && (f.Origin.X < -1 || f.Origin.X+f.Size.Width > width+1) {
			t.Errorf("%q %q reaches from %v to %v", v.Props.TestID, v.Text, f.Origin.X, f.Origin.X+f.Size.Width)
			return
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(app.Find("id:card"))
}
