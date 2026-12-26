package client

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Two syncs from the same cursor can be answered in the wrong order.
func TestDirectoryMirrorIgnoresAnEarlierAnswer(t *testing.T) {
	m := NewDirectoryMirror()
	answer := func(mode string, seq int64, title string) {
		m.Apply(protocol.DirectoryChangesResponse{Mode: mode, Cursor: protocol.DirectoryCursor{Epoch: "e", Seq: seq}, Sessions: []protocol.SessionSnapshot{{ID: "a", Title: title}}})
	}
	answer(protocol.DirectoryModeSnapshot, 1, "first")
	answer(protocol.DirectoryModeChanges, 3, "newest")
	answer(protocol.DirectoryModeChanges, 2, "older")
	if got := m.Sessions()[0].Title; got != "newest" || m.Cursor().Seq != 3 {
		t.Fatalf("the session is %q at %d", got, m.Cursor().Seq)
	}
	// A daemon that got a backup back answers with a snapshot.
	answer(protocol.DirectoryModeSnapshot, 1, "restored")
	if got := m.Sessions()[0].Title; got != "restored" {
		t.Fatalf("the session is %q", got)
	}
}
