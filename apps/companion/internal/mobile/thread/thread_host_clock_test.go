//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneElapsedTimesAreOnTheHostsClock has a step, a goal and background work that began five minutes ago on hosts whose clocks are off.
func TestPhoneElapsedTimesAreOnTheHostsClock(t *testing.T) {
	for name, ahead := range map[string]time.Duration{"ahead": 10 * time.Minute, "behind": -10 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			began := time.Now().Add(ahead - 5*time.Minute - 10*time.Second)
			r := fakehost.Start(t, func(h *fakehost.Host) {
				h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "w", ProjectID: "kaji", Title: "Fix the login", Cwd: "/kaji"}})
				h.Always(protocol.MsgFetchTimelineReq, protocol.FetchTimelineResponse{SessionID: "busy", Epoch: 1, LastSequence: 2, Rows: []protocol.TimelineRow{
					{SessionID: "busy", Epoch: 1, Sequence: 1, Timestamp: began, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: "t", Text: "Run the tests."}},
					{SessionID: "busy", Epoch: 1, Sequence: 2, Timestamp: began, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: "t", CallID: "c", ToolName: "shell", ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./session"}}},
				}})
			}, func(cx *core.Scope, app *state.AppState) core.Node {
				navigation.Mount(app)
				return core.View{Style: core.Style{Height: core.Pt(800)}, Children: []core.Node{PhoneView(cx, app)}}
			}, fakehost.RealTime(), nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en"}))
			r.SetClock(ahead)
			r.Host.Push(protocol.MsgSessionUpdateEvent, protocol.SessionSnapshot{ID: "busy", WorkspaceID: "w", Cwd: "/kaji", Title: "Fix the login", Provider: "codex", Status: protocol.SessionStatusRunning, Sequence: 1,
				Goal:           &protocol.SessionGoal{Objective: "Ship it", Status: protocol.GoalActive, StartedAt: began},
				BackgroundWork: []protocol.BackgroundWorkItem{{ID: "tests", Kind: "shell", Description: "Run the tests", StartedAt: began, HasOutput: true}}})
			r.WaitUntil(5*time.Second, func() bool {
				return core.Untracked(r.State.Scope, func() bool { return r.State.Session("busy") != nil })
			})
			r.Post(func() { r.State.OpenSession("busy") })
			r.WaitFor("id:thread-working", 5*time.Second)
			if !r.Exists("id:thread-working >> text:/^5 min$/") {
				t.Errorf("the running step does not say five minutes: %q", r.Texts())
			}
			r.Press("id:thread-beside")
			r.WaitFor("id:goal-row", 5*time.Second)
			if !r.Exists("id:goal-row >> text:/ · 5m/") {
				t.Errorf("the goal does not say five minutes: %q", r.Texts())
			}
			if !r.Exists("id:background-work-output-tests >> text:/ · 5 min/") {
				t.Errorf("the background work does not say five minutes: %q", r.Texts())
			}
		})
	}
}
