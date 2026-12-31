//go:build !js

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRowsFitANarrowConversation gives every kind of row long texts and the width that is left beside an open tool. Rows wrap or shorten what they say, and only code scrolls sideways.
func TestRowsFitANarrowConversation(t *testing.T) {
	const width = 250
	const long = "Read the orders of last night, compare them with the list of the warehouse and write down what is missing"
	const path = "apps/warehouse/internal/reports/last_night/missing_orders_by_customer_test.go"
	call := func(name string, status protocol.ToolCallStatus, d protocol.ToolCallDetail) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: name, ToolName: name, ToolStatus: status, Detail: &d}
	}
	for name, item := range map[string]protocol.TimelineItem{
		"prompt": {Type: protocol.TimelineUserMessage, Text: long},
		"prompt with files": {Type: protocol.TimelineUserMessage, Text: long, Attachments: []protocol.SessionAttachment{
			{Type: "uploaded_file", Name: path, Path: path}, {Type: "uploaded_file", Name: "picture-of-" + path + ".png", Path: path + ".png", MimeType: "image/png"},
			{Type: protocol.AttachmentSessionRef, Name: long, Path: "b"}, {Type: protocol.AttachmentFileQuote, Name: path + ":1200-1300", Path: path, Data: long}}},
		"reply":            {Type: protocol.TimelineAssistantMessage, Text: long, TurnModel: "a-model-with-a-rather-long-name-2026-12-27", TurnDurationMs: 65000, TurnToolCalls: 34, TurnUsage: &protocol.SessionUsage{InputTokens: 1_234_567, OutputTokens: 123_456, TotalCostUSD: 12.3456, CostUnknown: true}},
		"thought":          {Type: protocol.TimelineReasoning, Text: long},
		"command":          call("Bash", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./" + path + " -run TestMissingOrders", Output: long}),
		"failed command":   call("Bash", protocol.ToolCallFailed, protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./" + path, Output: long}),
		"edit":             call("Edit", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: path, OldString: "a", NewString: "b"}),
		"tool of a server": call("mcp__warehouse__compare_orders_with_the_list_of_the_warehouse", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"query": long}}),
		"message":          call("session_message", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Content: long, Description: long}),
		"checks given up":  call("checks_given_up", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent, Description: long}),
		"to-do list":       {Type: protocol.TimelineTodo, Todos: []protocol.TodoItem{{ID: "1", Content: long, Status: "in_progress"}}},
		"error":            {Type: protocol.TimelineError, Text: long},
		"repeated call":    {Type: protocol.TimelineError, Text: long, ErrorCode: protocol.ErrorCodeTurnRepeated, Repeat: &protocol.TurnRepeat{Tool: "mcp__warehouse__compare_orders", Calls: 20}},
		"notice":           {Type: protocol.TimelineNotification, Severity: "warning", Text: long},
		"limit":            {Type: protocol.TimelineNotification, Severity: "warning", Text: long, Limit: &protocol.TurnLimit{Kind: "turn", Measure: protocol.LimitMeasureUSD, Limit: 60, Used: 48}},
		"retry":            {Type: protocol.TimelineNotification, Severity: "warning", Text: long, Retry: &protocol.TurnRetry{Attempt: 1, Max: 3, WaitSeconds: 90, Error: long}},
		"decided in chat":  {Type: protocol.TimelineNotification, Severity: "info", Text: long, ChatAnswer: &protocol.ChatAnswer{Service: protocol.BotConnectorTelegram, Person: "Ana", PersonID: "7", Decision: protocol.ChatDenied, Subject: long}},
		"runs elsewhere":   {Type: protocol.TimelineNotification, Severity: "warning", Text: long, RemoteStop: &protocol.RemoteStop{HostName: "the-computer-in-the-warehouse-with-a-long-name", SessionID: "se-1", Title: long, State: protocol.RemoteStopWaiting}},
		"backup model":     {Type: protocol.TimelineModelBackup, Text: long, Handover: &protocol.ModelHandover{FromModel: "a-model-with-a-rather-long-name", ToModel: "another-model-with-a-long-name", Error: long}},
		"limit is over":    {Type: protocol.TimelineUsageResumed, Text: long},
		"resumed by hand":  {Type: protocol.TimelineUsageResumed, Text: long, ByUser: true},
		"went on":          {Type: protocol.TimelineUserMessage, Text: long, GoOn: true},
		"other agent":      {Type: protocol.TimelineProviderSwitch, FromProvider: "claude", ToProvider: "codex", Text: long},
		"compaction":       {Type: protocol.TimelineCompaction, Text: long, Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionManual, Instructions: long, BeforeTokens: 190000, AfterTokens: 20000, DurationMs: 65000}},
		"card of a plugin": {Type: protocol.TimelinePlugin, PluginID: "warehouse-orders-and-deliveries", Title: long, Text: long},
		"goal turn":        {Type: protocol.TimelineGoalTurn, Text: long, Goal: &protocol.TimelineGoal{Objective: long, Turn: 2, MaxTurns: 20}},
		"goal":             {Type: protocol.TimelineGoalAchieved, Text: long, Goal: &protocol.TimelineGoal{Objective: long, Turns: 12, TokensUsed: 1200000, DurationMs: 3600000}},
		"refused":          {Type: protocol.TimelineAutoReview, AutoReview: &protocol.AutoReview{Decision: protocol.AutoReviewBlock, Source: protocol.AutoReviewSourceModel, ToolName: "Bash", Target: "rm -rf " + path, Reason: long}},
		"cannot review":    {Type: protocol.TimelineAutoReview, AutoReview: &protocol.AutoReview{Decision: protocol.AutoReviewAsk, Source: protocol.AutoReviewSourceUnavailable, Notice: true}},
		"held back":        {Type: protocol.TimelinePromptCanceled, PluginID: "warehouse-orders-and-deliveries", Text: long, Cancel: &protocol.PromptCancel{Reason: long}},
		"cut short":        {Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedDaemonExit, Text: protocol.TurnCutByExitText, TurnDurationMs: 65000},
		"question":         {Type: protocol.TimelineQuestion, Asked: &protocol.AskedQuestion{ID: "q", Kind: "question", Title: long, Outcome: protocol.QuestionOutcomeAnswered, Items: []protocol.AskedItem{{Header: "Orders", Question: long, Answer: long}}, Notes: long}},
	} {
		t.Run(name, func(t *testing.T) {
			fits(t, width, func(cx *core.Scope, app *state.AppState) core.Node {
				row := protocol.TimelineRow{SessionID: "a", Epoch: 1, Sequence: 1, Item: item}
				return TimelineRowNode(cx, app, func() string { return "a" }, func() protocol.TimelineRow { return row }, chat.NewConversationState(cx), map[int64]*core.Ref{})
			})
		})
	}
	t.Run("folded turn", func(t *testing.T) {
		fits(t, width, func(cx *core.Scope, app *state.AppState) core.Node {
			e := chatview.Entry{Kind: chatview.EntryTurnSummary, HostSeq: 1, Summary: chatview.Summary{EditedFiles: 12, Commands: 34, ReadFiles: 56, Searches: 7, OtherTools: 8, Failed: 9}}
			return turnSummaryNode(cx, func() chatview.Entry { return e }, func(int64) {})
		})
	})
}

// fits fails the test when something in the node reaches over the edges of a window of the given width.
func fits(t *testing.T, width core.Points, node func(*core.Scope, *state.AppState) core.Node) {
	t.Helper()
	for _, desktop := range []bool{true, false} {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
			if desktop {
				app.UseWorkbench()
			}
			app.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", Provider: "demo", Title: "Read the orders of last night and compare them with the list", Status: protocol.SessionStatusIdle}})
			return core.View{TestID: "row", Children: []core.Node{node(cx, app)}}
		}, nsgotest.Size(width, 1200))
		app.Settle()
		var walk func(v *nsgotest.View)
		walk = func(v *nsgotest.View) {
			// Code scrolls sideways.
			if v.Content.Width > v.Frame.Size.Width+1 {
				return
			}
			if f := v.WindowFrame(); f.Size.Width > 0 && f.Size.Height > 0 && (f.Origin.X < -1 || f.Origin.X+f.Size.Width > width+1) {
				t.Errorf("Kaji Desktop %v: %q %q reaches from %v to %v", desktop, v.Props.TestID, v.Text, f.Origin.X, f.Origin.X+f.Size.Width)
				return
			}
			for _, c := range v.Children {
				walk(c)
			}
		}
		walk(app.Find("id:row"))
	}
}
