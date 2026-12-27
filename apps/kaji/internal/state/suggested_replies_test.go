package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSuggestedRepliesHarness(t *testing.T, initial protocol.DaemonConfig, sess protocol.SessionSnapshot) *configSaveHarness {
	t.Helper()
	h := newConfigSaveHarness(t, initial)
	cx := h.s.Scope
	h.s.ConnStatus = core.NewSignal(cx, "connected")
	h.s.ServerInfo = core.NewSignal(cx, protocol.ServerInfoPayload{
		Features: protocol.ServerFeatures{SuggestReplies: true},
		Access:   &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceWrite}},
	})
	h.s.Sessions = core.NewSignalFunc(cx, []protocol.SessionSnapshot{sess}, nil)
	h.s.SelectedSessionID = core.NewSignal(cx, sess.ID)
	h.s.ComposerDraft = core.NewSignal(cx, "")
	h.s.PendingAttachments = core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil)
	h.s.SuggestedReplies = newSuggestedRepliesState(cx, h.s)
	return h
}

func TestSuggestedRepliesWaitsForConfigSave(t *testing.T) {
	sess := protocol.SessionSnapshot{ID: "se-1", Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 4}
	h := newSuggestedRepliesHarness(t, protocol.DaemonConfig{}, sess)
	h.daemon.noSuggest(t)

	// Switching suggestions on updates local DaemonConfig at once, but must wait for SetDaemonConfig to confirm before asking the daemon.
	h.s.UpdateDaemonConfig(func(c *protocol.DaemonConfig) { c.MetadataGeneration.SuggestReplies = true }, nil)
	if !h.s.ConfigSaving() {
		t.Fatal("ConfigSaving() is false while SetDaemonConfig is in flight")
	}
	save := h.daemon.nextSave(t)
	if !save.cfg.MetadataGeneration.SuggestReplies {
		t.Fatal("SetDaemonConfig did not carry SuggestReplies=true")
	}
	h.daemon.noSuggest(t)

	// A failed save reverts SuggestReplies and must not trigger a request.
	h.daemon.reply(save, protocol.DaemonConfig{}, "disk full")
	h.runPost(t)
	if h.s.ConfigSaving() || h.s.DaemonConfig.GetUntracked().MetadataGeneration.SuggestReplies {
		t.Fatalf("after failed save: saving=%v suggest=%v", h.s.ConfigSaving(), h.s.DaemonConfig.GetUntracked().MetadataGeneration.SuggestReplies)
	}
	h.daemon.noSuggest(t)

	// A confirmed save triggers SuggestReplies right away and populates List.
	h.s.UpdateDaemonConfig(func(c *protocol.DaemonConfig) { c.MetadataGeneration.SuggestReplies = true }, nil)
	save = h.daemon.nextSave(t)
	h.daemon.noSuggest(t)
	h.daemon.reply(save, save.cfg, "")
	h.runPost(t)
	if h.s.ConfigSaving() {
		t.Fatal("ConfigSaving() stayed true after save confirmed")
	}

	req := h.daemon.nextSuggest(t)
	if req.sessionID != "se-1" {
		t.Fatalf("requested session = %q, want se-1", req.sessionID)
	}
	h.daemon.replySuggest(req, []string{"Run tests", "Open PR"}, "")
	h.runPost(t)
	if got := core.Untracked(h.s.Scope, h.s.SuggestedReplies.List); !slices.Equal(got, []string{"Run tests", "Open PR"}) {
		t.Fatalf("List() = %q, want [Run tests Open PR]", got)
	}
}

func TestSuggestedRepliesWaitsForKnownConfigAndSessionState(t *testing.T) {
	on := protocol.DaemonConfig{MetadataGeneration: protocol.MetadataGenerationConfig{SuggestReplies: true}}
	base := protocol.SessionSnapshot{ID: "se-1", Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 2}

	t.Run("unknown config", func(t *testing.T) {
		h := newConfigSaveHarness(t, on)
		cx := h.s.Scope
		h.s.ActiveHostID.Set("remote") // cfgReadHost still holds "local", as right after a host switch
		h.s.ConnStatus = core.NewSignal(cx, "connected")
		h.s.ServerInfo = core.NewSignal(cx, protocol.ServerInfoPayload{
			Features: protocol.ServerFeatures{SuggestReplies: true},
			Access:   &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceWrite}},
		})
		h.s.Sessions = core.NewSignalFunc(cx, []protocol.SessionSnapshot{base}, nil)
		h.s.SelectedSessionID = core.NewSignal(cx, base.ID)
		h.s.ComposerDraft = core.NewSignal(cx, "")
		h.s.PendingAttachments = core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil)
		h.s.SuggestedReplies = newSuggestedRepliesState(cx, h.s)
		h.daemon.noSuggest(t)

		h.s.applyDaemonConfigRead(on)
		req := h.daemon.nextSuggest(t)
		h.daemon.replySuggest(req, []string{"Check logs"}, "")
		h.runPost(t)
		if got := core.Untracked(h.s.Scope, h.s.SuggestedReplies.List); !slices.Equal(got, []string{"Check logs"}) {
			t.Fatalf("List() after config read = %q, want [Check logs]", got)
		}
	})

	// Sessions that daemon repliesFit excludes must not ask or poison asked before they become eligible.
	for name, excluded := range map[string]protocol.SessionSnapshot{
		"archived":  {ID: "se-1", Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 2, Archived: true},
		"waiting":   {ID: "se-1", Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 2, WaitingOn: &protocol.SessionWaitingOn{Subagents: 1}},
		"side chat": {ID: "se-1", Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 2, SideChatOf: "parent"},
		"demo":      {ID: "se-1", Provider: "demo", Status: protocol.SessionStatusIdle, LastSequence: 2},
		"empty":     {ID: "se-1", Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 0},
	} {
		t.Run(name, func(t *testing.T) {
			hh := newSuggestedRepliesHarness(t, on, excluded)
			hh.daemon.noSuggest(t)
			if name == "archived" || name == "waiting" {
				// Becoming eligible with the same LastSequence must now ask.
				hh.s.Sessions.Set([]protocol.SessionSnapshot{base})
				req := hh.daemon.nextSuggest(t)
				hh.daemon.replySuggest(req, []string{"Proceed"}, "")
				hh.runPost(t)
				if got := core.Untracked(hh.s.Scope, hh.s.SuggestedReplies.List); !slices.Equal(got, []string{"Proceed"}) {
					t.Fatalf("List() after becoming eligible = %q, want [Proceed]", got)
				}
			}
		})
	}
}

func TestSuggestedRepliesRetriesAfterRPCErrorNotEmptyAnswer(t *testing.T) {
	on := protocol.DaemonConfig{MetadataGeneration: protocol.MetadataGenerationConfig{SuggestReplies: true}}
	sess := protocol.SessionSnapshot{ID: "se-1", Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 5}
	h := newSuggestedRepliesHarness(t, on, sess)

	// A transport/RPC error clears asked so reconnecting can retry.
	req := h.daemon.nextSuggest(t)
	h.daemon.replySuggest(req, nil, "connection reset")
	h.runPost(t)
	h.s.ConnStatus.Set("disconnected")
	h.s.ConnStatus.Set("connected")

	req = h.daemon.nextSuggest(t)
	// An empty answer without error (model returned nothing or failed server-side) must not retry on reconnect.
	h.daemon.replySuggest(req, nil, "")
	h.runPost(t)
	h.s.ConnStatus.Set("disconnected")
	h.s.ConnStatus.Set("connected")
	h.daemon.noSuggest(t)
}

func TestSuggestedRepliesHiddenWhileUploading(t *testing.T) {
	on := protocol.DaemonConfig{MetadataGeneration: protocol.MetadataGenerationConfig{SuggestReplies: true}}
	sess := protocol.SessionSnapshot{ID: "se-1", Provider: "claude", Status: protocol.SessionStatusIdle, LastSequence: 3}
	h := newSuggestedRepliesHarness(t, on, sess)
	h.s.Chat = &ChatUXState{app: h.s, uploads: core.NewSignalFunc(h.s.Scope, []ComposerUpload(nil), nil)}

	req := h.daemon.nextSuggest(t)
	h.daemon.replySuggest(req, []string{"Ship it"}, "")
	h.runPost(t)
	if got := core.Untracked(h.s.Scope, h.s.SuggestedReplies.List); !slices.Equal(got, []string{"Ship it"}) {
		t.Fatalf("List() = %q, want [Ship it]", got)
	}

	h.s.Chat.uploads.Set([]ComposerUpload{{ID: "up-1", key: h.s.Chat.draftKey(), Name: "shot.png"}})
	if got := core.Untracked(h.s.Scope, h.s.SuggestedReplies.List); got != nil {
		t.Fatalf("List() while uploading = %q, want nil", got)
	}
	h.s.Chat.uploads.Set(nil)
	if got := core.Untracked(h.s.Scope, h.s.SuggestedReplies.List); !slices.Equal(got, []string{"Ship it"}) {
		t.Fatalf("List() after upload cleared = %q, want [Ship it]", got)
	}
}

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
