package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The workers of a swarm come first in the list, as they are newer, but a workspace opens at the session that started them.
func TestWorkspaceOpensAtTheSessionNoOtherStarted(t *testing.T) {
	s := func(id, workspace, parent string, archived bool) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: id, WorkspaceID: workspace, ParentSessionID: parent, Archived: archived}
	}
	idx := buildWSAgentSummaryIndex([]protocol.SessionSnapshot{
		s("old", "swarm", "", true), s("worker", "swarm", "lead", false), s("lead", "swarm", "", false), s("earlier", "swarm", "", false),
		s("moved", "alone", "elsewhere", false), s("second", "alone", "elsewhere", false),
	})
	for workspace, want := range map[string]string{"swarm": "lead", "alone": "moved"} {
		if got := idx.sessions[idx.byWS[workspace].firstLiveIdx].ID; got != want {
			t.Errorf("%s opens at %s, want %s", workspace, got, want)
		}
	}
}
