package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A rewind that wrote over files offers to put them back, and one that wrote nothing does not offer what an earlier one replaced.
func TestRewindOfFilesOffersUndo(t *testing.T) {
	for name, c := range map[string]struct {
		before, after []string
		offers        bool
	}{
		"files went back":       {nil, []string{"c1"}, true},
		"nothing to write":      {[]string{"c1"}, []string{"c1"}, false},
		"an older daemon":       {nil, nil, false},
		"files went back twice": {[]string{"c1"}, []string{"c1", "c2"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			s, d, q := newResendTest(t)
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1", FilesBeforeRewind: c.before}})
			s.Shell = newShellUIState(s.Scope, s)
			seq := s.Shell.undoSeq
			row := sentRow(s, 3)
			s.RewindTargetRow = core.NewSignal(s.Scope, &row)
			s.RewindSessionWithMode("se-1", 3, "files")
			var back protocol.RewindSessionRequest
			sm := d.request(t, protocol.MsgRewindSessionReq, &back)
			if back.Mode != "files" || back.ToSequence != 3 {
				t.Fatalf("went back with %+v", back)
			}
			d.answer(sm, protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", FilesBeforeRewind: c.after}, "")
			q.drainUntil(t, "the answer", func() bool { return s.RewindTargetRow.GetUntracked() == nil })
			if offers := s.Shell.undoSeq > seq; offers != c.offers {
				t.Fatalf("offers Undo: %v", offers)
			}
			if !c.offers {
				return
			}
			s.Shell.UndoLast()
			d.request(t, protocol.MsgRewindSessionReq, &back)
			if back.Mode != protocol.RewindUndoFiles || back.SessionID != "se-1" {
				t.Fatalf("Undo asked for %+v", back)
			}
		})
	}
}
