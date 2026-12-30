package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The daemon's own words after a restart are marked as such, and the user's prompt that is sent again is not.
func TestOnlyTheDaemonsPromptAfterARestartIsMarked(t *testing.T) {
	for name, c := range map[string]struct {
		began bool
		goOn  bool
	}{
		"a turn that had begun":     {began: true, goOn: true},
		"a prompt nobody had taken": {began: false, goOn: false},
	} {
		t.Run(name, func(t *testing.T) {
			st, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			snap, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-cut", Cwd: t.TempDir(), Provider: "demo", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", LastUserText: "Ship it", Labels: map[string]string{resumeOnStartupLabel: "true"}})
			if err != nil {
				t.Fatal(err)
			}
			rows := []protocol.TimelineItem{{Type: protocol.TimelineUserMessage, ID: "msg-1", TurnID: "turn-1", Text: "Ship it"}}
			if c.began {
				rows = append(rows, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "a-1", TurnID: "turn-1", Text: "On it."})
			}
			for _, it := range rows {
				if _, err := st.AppendTimelineRow(snap.ID, snap.Epoch, it); err != nil {
					t.Fatal(err)
				}
			}
			reg := providers.NewRegistry(protocol.DaemonConfig{})
			reg.Register(providers.NewMockProvider())
			mgr, err := NewManager(st, reg)
			if err != nil {
				t.Fatal(err)
			}
			if n := mgr.ResumeRecoveredSessions(""); n != 1 {
				t.Fatalf("resumed %d sessions, want 1", n)
			}
			done := waitSession(t, mgr, snap.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle })
			if done.LastUserText != "Ship it" {
				t.Errorf("the user's last words are %q", done.LastUserText)
			}
			all, _, _, err := st.FetchTimeline(snap.ID, 0, 100, true)
			if err != nil {
				t.Fatal(err)
			}
			var last protocol.TimelineItem
			for _, r := range all {
				if r.Item.Type == protocol.TimelineUserMessage {
					last = r.Item
				}
			}
			if last.TurnID == "turn-1" || last.GoOn != c.goOn {
				t.Errorf("the prompt after the restart is %+v, want goOn %v", last, c.goOn)
			}
		})
	}
}
