//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFleetShowsClusterWideWorkspacesAndKPIs(t *testing.T) {
	r, s := startAway(t, FleetScreen)
	r.Post(func() {
		s.Workspaces.Set([]protocol.Workspace{
			{ID: "ws-local-run", Title: "Local Runner", BoardStatus: protocol.BoardInProgress},
		})
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "sess-local-run", WorkspaceID: "ws-local-run", Status: protocol.SessionStatusRunning, Provider: "codex"},
		})
		s.RemoteSessions.Set(map[string]state.RemoteHost{
			"build": {
				ID:     "build",
				Name:   "BuildBox",
				Status: state.RemoteOnline,
				Workspaces: []protocol.Workspace{
					{ID: "ws-remote-attn", Title: "Remote Deploy", BoardStatus: protocol.BoardInReview},
					{ID: "ws-remote-arena", Title: "Remote Arena A", ArenaGroupID: "arena-remote"},
				},
				Sessions: []protocol.SessionSnapshot{
					{
						ID:                 "sess-remote-attn",
						WorkspaceID:        "ws-remote-attn",
						Status:             protocol.SessionStatusRunning,
						AttentionRequired:  true,
						AttentionReason:    protocol.AttentionPermission,
						PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-remote"}},
						Provider:           "claude",
					},
					{
						ID:          "sess-remote-arena",
						WorkspaceID: "ws-remote-arena",
						Status:      protocol.SessionStatusRunning,
						Provider:    "codex",
					},
				},
			},
			"offline": {
				ID:     "offline",
				Name:   "DeadBox",
				Status: state.RemoteOffline,
				Workspaces: []protocol.Workspace{
					{ID: "ws-dead", Title: "Offline Task", BoardStatus: protocol.BoardInProgress},
				},
				Sessions: []protocol.SessionSnapshot{
					{ID: "sess-dead", WorkspaceID: "ws-dead", Status: protocol.SessionStatusRunning, AttentionRequired: true},
				},
			},
		})
	})
	r.Settle()

	// Both local and online remote workspaces appear in Fleet's lanes list.
	if !r.Exists("id:fleet-lane-ws-local-run") {
		t.Error("expected local workspace row id:fleet-lane-ws-local-run in Fleet")
	}
	remoteKey := state.RemoteHostKey("build", "ws-remote-attn")
	if !r.Exists("id:fleet-lane-" + remoteKey) {
		t.Errorf("expected remote workspace row id:fleet-lane-%s in Fleet", remoteKey)
	}
	if !r.Exists("id:fleet-lane-" + remoteKey + " >> text:BuildBox") {
		t.Error("expected remote host badge 'BuildBox' on remote lane in Fleet")
	}
	// Offline host row shows its offline badge and does not inflate live KPIs.
	deadKey := state.RemoteHostKey("offline", "ws-dead")
	if !r.Exists("id:fleet-lane-" + deadKey + " >> text:Offline") {
		t.Error("expected offline host row to show Offline badge")
	}

	// KPIs sum active + online remote hosts and exclude offline hosts.
	if !r.Exists("id:fleet-kpi-running >> text:2") {
		t.Error("expected running KPI to count 2 sessions across active + online remote hosts, without the one that waits for an answer and the offline host")
	}
	if !r.Exists("id:fleet-kpi-attention >> text:1") {
		t.Error("expected attention KPI to count 1 waiting remote session (excluding offline)")
	}
	if !r.Exists("id:fleet-kpi-review >> text:1") {
		t.Error("expected review KPI to count 1 remote workspace in review")
	}

	// Remote arena group is rendered in Fleet.
	if !r.Exists("id:fleet-arena-section >> text:Remote Arena A") {
		t.Error("expected remote arena workspace in Fleet arena section")
	}

	// Switch to Kanban board view and verify remote card appears in Review column with host name.
	r.Press("id:fleet-tab-kanban")
	r.Settle()
	if !r.Exists("id:kanban-card-" + remoteKey) {
		t.Errorf("expected remote Kanban card id:kanban-card-%s", remoteKey)
	}
	if !r.Exists("id:kanban-card-" + remoteKey + " >> text:BuildBox") {
		t.Error("expected remote Kanban card to show host badge BuildBox")
	}
	if !r.Exists("id:kanban-card-ws-local-run") {
		t.Error("expected local Kanban card in board view")
	}
}

// TestFleetCountsLikeTheControlDigest puts each session under the one state that the digest gives it. What is blocked needs attention like what has a request open.
func TestFleetCountsLikeTheControlDigest(t *testing.T) {
	sessions := []protocol.SessionSnapshot{
		{ID: "run", Status: protocol.SessionStatusRunning, LastSequence: 3},
		{ID: "start", Status: protocol.SessionStatusInitializing},
		{ID: "asks", Status: protocol.SessionStatusRunning, LastSequence: 3, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "needs", Status: protocol.SessionStatusIdle, LastSequence: 3, Progress: &protocol.SessionProgress{Needs: []protocol.SessionNeed{{Kind: "approval", Text: "May I merge?", Since: time.Now()}}}},
		{ID: "unread", Status: protocol.SessionStatusIdle, LastSequence: 3, AttentionRequired: true, AttentionReason: protocol.AttentionFinished},
		{ID: "failed", Status: protocol.SessionStatusError, LastSequence: 3, LastError: "exit status 1"},
		{ID: "gone", Status: protocol.SessionStatusRunning, Archived: true},
	}
	digest := map[string]int{}
	for i := range sessions {
		sessions[i].WorkspaceID = "w"
		digest[protocol.SessionHookState(sessions[i])]++
	}
	for host, key := range map[string]string{"": "w", "build": state.RemoteHostKey("build", "w")} {
		got := map[string]fleetWSStats{}
		fillFleetHostSessionStats(got, host, sessions)
		if st := got[key]; st.running != digest[protocol.HookStateRunning] || st.attention != digest[protocol.HookStateNeedsInput]+digest[protocol.HookStateBlocked] || st.running != 2 || st.attention != 2 || st.total != 6 || st.rank != 0 || !st.hasCompleted {
			t.Errorf("host %q counts %+v, the digest %v", host, st, digest)
		}
	}
}
