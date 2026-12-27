package state

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A /steer the daemon refuses comes back to the composer it was typed in, and without a session it stays a message.
func TestRefusedSteerCommandComesBack(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Commands = core.NewSignalFunc(s.Scope, []protocol.CommandSuggestion(nil), nil)
	s.Prompts = newPromptsState(s.Scope, s)
	s.ComposerDraft.Set("/steer use the other key")
	s.SendPrompt("/steer use the other key")
	var req protocol.SteerSessionRequest
	sm := d.next(t, &req)
	if sm.Type != protocol.MsgSessionSteerReq || req.SessionID != "se-1" || req.Text != "use the other key" {
		t.Fatalf("sent %s %+v", sm.Type, req)
	}
	if got := s.ComposerDraft.GetUntracked(); got != "" {
		t.Fatalf("the composer still holds %q", got)
	}
	d.answer(sm, protocol.SessionSnapshot{}, "the turn is over")
	q.drainUntil(t, "the command to come back", func() bool { return s.ComposerDraft.GetUntracked() == "/steer use the other key" })

	s.SelectedSessionID.Set("")
	if s.handleSlashCommand("/steer use the other key") {
		t.Fatal("a /steer without a session was taken and dropped")
	}
}

// A saved prompt that did not run shows its form again with what was filled in, but not over another composer.
func TestFailedPromptKeepsItsFields(t *testing.T) {
	prompt := protocol.SavedPrompt{Name: "triage", Fields: []protocol.PromptField{{Name: "area", Required: true}}}
	for name, action := range map[string]PromptAction{"run": PromptRun, "insert": PromptInsert} {
		t.Run(name, func(t *testing.T) {
			s, d, q := newPromptTestState(t)
			p := newPromptsState(s.Scope, s)
			p.List.Set([]protocol.SavedPrompt{prompt})
			submit := func() protocol.SessionMessage {
				t.Helper()
				p.Start("triage", action, nil)
				p.Submit(map[string]string{"area": "the login page"})
				if p.Form.GetUntracked() != nil {
					t.Fatal("the form stayed open while the prompt was on its way")
				}
				return d.next(t, new(map[string]any))
			}
			d.answer(submit(), protocol.SessionSnapshot{}, "the prompt cannot be read")
			q.drainUntil(t, "the form", func() bool { return p.Form.GetUntracked() != nil })
			if got := p.Form.GetUntracked(); got.Values["area"] != "the login page" || got.Action != action {
				t.Fatalf("the form came back as %+v", got)
			}

			p.Form.Set(nil)
			toasts := countToasts(s)
			before := toasts()
			sm := submit()
			s.SelectedSessionID.Set("se-2")
			d.answer(sm, protocol.SessionSnapshot{}, "still not")
			q.drainUntil(t, "the refusal", func() bool { return toasts() > before })
			if p.Form.GetUntracked() != nil {
				t.Fatal("the form of one session opened over another")
			}
		})
	}
}

// Two presses on a file read it twice. What was typed after the first answer survives the second.
func TestSecondReadOfAFileKeepsWhatWasTyped(t *testing.T) {
	_, s, _ := startSurfaceApp(t)
	s.SelectWorkspace("a")
	read := openFileTabFrom(protocol.FileReadResponse{Path: "notes.md", Content: "one", Revision: "one"})
	if !s.showOpenFileTab(read) {
		t.Fatal("the first answer opened no tab")
	}
	s.UpdateOpenFileContent("one and mine")
	if s.showOpenFileTab(read) {
		t.Fatal("the second answer opened another tab")
	}
	if tabs := s.OpenFiles.GetUntracked(); len(tabs) != 1 || tabs[0].Content != "one and mine" || s.OpenFileContent.GetUntracked() != "one and mine" {
		t.Fatalf("the editor holds %q, the tabs %+v", s.OpenFileContent.GetUntracked(), tabs)
	}
}

// A request names all labels of a workspace. Two picked in quick succession must both stay.
func TestLabelsPickedTogetherBothStay(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", LabelIDs: []string{"old"}}})
	type assign struct {
		LabelIDs []string `json:"labelIds"`
	}
	s.ToggleWorkspaceLabel("ws-1", "a", true)
	s.ToggleWorkspaceLabel("ws-1", "b", true)
	s.ToggleWorkspaceLabel("ws-1", "old", false)
	var last assign
	for deadline := time.After(5 * time.Second); !slices.Equal(last.LabelIDs, []string{"a", "b"}); {
		select {
		case sm := <-d.requests:
			last = assign{}
			if err := json.Unmarshal(sm.Data, &last); err != nil {
				t.Fatal(err)
			}
			d.answerWith(sm, protocol.Workspace{ID: "ws-1", LabelIDs: last.LabelIDs})
		case <-time.After(5 * time.Millisecond):
			q.drain()
		case <-deadline:
			t.Fatalf("the last request assigned %q", last.LabelIDs)
		}
	}
	q.drainUntil(t, "the labels", func() bool { return slices.Equal(s.Workspaces.GetUntracked()[0].LabelIDs, []string{"a", "b"}) })
	q.drainUntil(t, "the end of the requests", func() bool { return len(s.labelEdits) == 0 })
}

// The prompt a rewind takes out of a conversation goes back to its composer, also when the user reads another one by the time the files are back.
func TestRewoundPromptReturnsToItsOwnConversation(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.tsync = newTimelineSync()
	row := protocol.TimelineRow{SessionID: "se-1", Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "use the other key"}}
	s.RewindTargetRow = core.NewSignalFunc(s.Scope, &row, nil)
	key := s.Chat.SessionDraftKey("se-1")
	s.RewindSessionWithMode("se-1", 3, "conversation")
	sm := d.next(t, new(map[string]any))
	if sm.Type != protocol.MsgRewindSessionReq {
		t.Fatalf("sent %s", sm.Type)
	}
	s.SelectedSessionID.Set("se-2")
	q.drain()
	d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1"}, "")
	q.drainUntil(t, "the end of the rewind", func() bool { return s.RewindTargetRow.GetUntracked() == nil })
	if got := s.Chat.Draft(key).Text; got != "use the other key" {
		t.Fatalf("the composer of the conversation holds %q", got)
	}
	if got := s.ComposerDraft.GetUntracked(); got != "" {
		t.Fatalf("the composer on screen holds %q", got)
	}
}
