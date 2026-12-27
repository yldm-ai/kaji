//go:build !js

package thread

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSubagentTranscript opens a sub-agent's own timeline, which shows its steps and its words in full and keeps them while it slides out.
func TestPhoneSubagentTranscript(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en", FontScale: 1.3}, core.Size{Width: 320, Height: 640}, loginTurn(), PhoneView)
	s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		a := all[0]
		a.ProviderSubagents = []protocol.ProviderSubagent{{ID: "sub", ParentSessionID: "a", Description: "Read the session package", Title: "Explore", Subtitle: "Haiku 4.5", Status: protocol.ProviderSubagentCompleted}}
		return []protocol.SessionSnapshot{a}
	})
	s.state.SubagentViewer().Set(state.SubagentRef{ParentSessionID: "a", SubagentID: "sub"})
	s.WaitFor("id:subagent-transcript-dialog >> text:No activity yet", 3*time.Second)

	output := strings.Repeat("line\n", 40) + "FAIL"
	s.state.SubagentTimelineSignal("a", "sub").Set([]protocol.TimelineRow{
		{SessionID: "a", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "The store is shared,\nso look there first."}},
		{SessionID: "a", Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallFailed, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./session", Description: "Run the tests", Output: output}}},
		{SessionID: "a", Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "The store keeps one token."}},
	})
	s.Settle()
	const sheet = "id:subagent-transcript-dialog >> "
	for _, want := range []string{"text:Read the session package", "text:Completed · Explore · Haiku 4.5", "text:/so look there first/", "text:Run the tests", "text:go test ./session", "text:The store keeps one token."} {
		s.WaitFor(sheet+want, 3*time.Second)
	}
	s.Back()
	s.WaitUntil(3*time.Second, func() bool { return s.state.SubagentViewer().GetUntracked() == state.SubagentRef{} })
}

// TestPhoneSubagentStepsOpen opens what a sub-agent's command printed on a page, and the sub-agent that it started in its place.
func TestPhoneSubagentStepsOpen(t *testing.T) {
	const inner = "/tmp/in ner:1.jsonl"
	s := startPhone(t, core.Environment{Locale: "en", FontScale: 1}, core.Size{Width: 390, Height: 844}, loginTurn(), func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: phone.Fill, Children: []core.Node{
			PhoneView(cx, app),
			core.Show{When: func() bool { return navigation.Of(app.Shell).PhoneTop().Page == navigation.PhoneThreadDetail }, Then: func(cx *core.Scope) core.Node {
				return outputPage(cx, app, strings.TrimPrefix(core.Untracked(cx, navigation.Of(app.Shell).PhoneTop).ID, "output:"))
			}},
		}}
	})
	s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		a := all[0]
		a.ProviderSubagents = []protocol.ProviderSubagent{
			{ID: "outer", ParentSessionID: "a", Description: "Map the repo", Status: protocol.ProviderSubagentRunning},
			{ID: inner, ParentSessionID: "a", ParentSubagentID: "outer", Description: "Read the store", Status: protocol.ProviderSubagentRunning},
		}
		return []protocol.SessionSnapshot{a}
	})
	shell := func(does, command, output string) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command, Description: does, Output: output}}
	}
	s.state.SubagentTimelineSignal("a", "outer").Set([]protocol.TimelineRow{
		{SessionID: "a", Sequence: 1, Item: shell("Run the tests", "go test ./session", "all tests passed")},
		{SessionID: "a", Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Task", ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent, SubAgentID: inner, Description: "Ask for the store"}}},
	})
	s.state.SubagentTimelineSignal("a", inner).Set([]protocol.TimelineRow{{SessionID: "a", Sequence: 1, Item: shell("Print the store", "cat store.go", "package store")}})
	s.state.SubagentViewer().Set(state.SubagentRef{ParentSessionID: "a", SubagentID: "outer"})
	const sheet, step = "id:subagent-transcript-dialog >> ", "id:subagent-transcript-dialog >> id:thread-step >> text:"
	opens := func(does, output string) {
		t.Helper()
		s.WaitFor(step+does, 3*time.Second)
		s.Settle()
		s.Press(step + does)
		s.WaitFor("id:thread-output-text >> text:/"+output+"/", 3*time.Second)
		s.WaitForGone("id:subagent-transcript-dialog", 3*time.Second)
		s.Post(func() { navigation.Of(s.state.Shell).MobileBack() })
		s.WaitFor(step+does, 3*time.Second)
		s.Settle()
	}
	opens("Run the tests", "all tests passed")
	if s.Exists(sheet + "id:subagent-transcript-back") {
		t.Error("a sub-agent of the session leads back to another one")
	}
	s.Press(step + "Ask for the store")
	opens("Print the store", "package store")
	s.Press(sheet + "id:subagent-transcript-back")
	s.WaitFor(step+"Run the tests", 3*time.Second)
}
