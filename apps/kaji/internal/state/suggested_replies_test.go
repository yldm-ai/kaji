package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestATurnCutShortOffersToGoOn(t *testing.T) {
	s, _, _ := newResendTest(t)
	s.SelectedSessionID.Set("se-1")
	s.SuggestedReplies = newSuggestedRepliesState(s.Scope, s)
	prompt := protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Run the tests"}
	work := protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash"}
	stopped := protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedStopped}
	idle := protocol.SessionSnapshot{ID: "se-1", Status: protocol.SessionStatusIdle}
	running, asks := idle, idle
	running.Status = protocol.SessionStatusRunning
	asks.QueuedMessages = []protocol.QueuedMessage{{ID: "q", Text: "And then"}}
	for name, tc := range map[string]struct {
		session protocol.SessionSnapshot
		rows    []protocol.TimelineItem
		draft   string
		want    []string
	}{
		"stopped":                 {idle, []protocol.TimelineItem{prompt, work, stopped}, "", []string{"Continue"}},
		"cut off by the daemon":   {idle, []protocol.TimelineItem{prompt, work, {Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedDaemonExit}}, "", []string{"Continue"}},
		"failed":                  {idle, []protocol.TimelineItem{prompt, work, {Type: protocol.TimelineError, Text: "exit status 1"}}, "", []string{"Continue"}},
		"stalled":                 {idle, []protocol.TimelineItem{prompt, work, {Type: protocol.TimelineError, ErrorCode: protocol.ErrorCodeTurnStalled}}, "", []string{"Continue"}},
		"nobody is signed in":     {idle, []protocol.TimelineItem{prompt, work, {Type: protocol.TimelineError, ErrorCode: protocol.ErrorCodeTurnSignIn}}, "", nil},
		"the agent had not begun": {idle, []protocol.TimelineItem{prompt, work, prompt, stopped}, "", nil},
		"done":                    {idle, []protocol.TimelineItem{prompt, work, {Type: protocol.TimelineAssistantMessage, Text: "Done."}}, "", nil},
		"something is typed":      {idle, []protocol.TimelineItem{prompt, work, stopped}, "Use the other", nil},
		"at work again":           {running, []protocol.TimelineItem{prompt, work, stopped}, "", nil},
		"a message waits":         {asks, []protocol.TimelineItem{prompt, work, stopped}, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			rows := make([]protocol.TimelineRow, len(tc.rows))
			for i, it := range tc.rows {
				rows[i] = protocol.TimelineRow{SessionID: "se-1", Sequence: int64(i + 1), Item: it}
			}
			s.Sessions.Set([]protocol.SessionSnapshot{tc.session})
			s.TimelineSignal("se-1").Set(rows)
			s.ComposerDraft.Set(tc.draft)
			if got := core.Untracked(s.Scope, s.SuggestedReplies.Offered); !slices.Equal(got, tc.want) {
				t.Errorf("offers %q, want %q", got, tc.want)
			}
		})
	}
}
