//go:build !js

package company

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMergeRemoteControlRosterIncludesOnlineClusterBotsAndSessions(t *testing.T) {
	now := time.Now()
	base := BuildControlRoster(
		[]protocol.StudioEmployee{{ID: "ken", Name: "Ken", Room: "engineering"}},
		nil,
		[]protocol.Bot{{ID: "ken", Name: "Ken", Provider: "codex"}},
		nil,
		OfficeFloors{},
		1,
		now,
	)

	remotes := []state.RemoteHost{
		{
			ID:     "build",
			Name:   "BuildBox",
			Status: state.RemoteOnline,
			Bots: []protocol.Bot{
				{ID: "bot-ci", Name: "CI Bot", Provider: "claude", HomeSessionID: "sess-ci"},
			},
			Sessions: []protocol.SessionSnapshot{
				{
					ID:                "sess-ci",
					Title:             "CI Home",
					Status:            protocol.SessionStatusRunning,
					AttentionRequired: true,
					AttentionReason:   protocol.AttentionPermission,
					PendingPermissions: []protocol.SessionPermissionRequest{
						{ID: "p1", ToolName: "Bash", Command: "go test ./..."},
					},
					UpdatedAt: now,
				},
				{
					ID:        "sess-standalone",
					Title:     "Remote Refactor",
					Provider:  "codex",
					Model:     "o4-mini",
					Status:    protocol.SessionStatusRunning,
					UpdatedAt: now,
				},
			},
		},
		{
			ID:     "offline",
			Name:   "DeadBox",
			Status: state.RemoteOffline,
			Bots:   []protocol.Bot{{ID: "bot-dead", Name: "Dead Bot", Provider: "demo"}},
			Sessions: []protocol.SessionSnapshot{
				{ID: "sess-dead", Title: "Dead Session", Status: protocol.SessionStatusRunning, UpdatedAt: now},
			},
		},
	}

	merged := MergeRemoteControlRoster(base, remotes, now)
	if len(merged) != 3 {
		t.Fatalf("merged roster len = %d, want 3 (local Ken + remote CI Bot + remote standalone session); got %+v", len(merged), merged)
	}

	// Attention-needing remote bot ranks first, working remote standalone session second, idle local staff third.
	if merged[0].HostID != "build" || merged[0].HostName != "BuildBox" || merged[0].BotID != "bot-ci" || merged[0].Status != CtrlAttention || len(merged[0].Permissions) != 1 {
		t.Errorf("merged[0] = %+v, want BuildBox CI Bot waiting on permission", merged[0])
	}
	if merged[1].HostID != "build" || merged[1].HostName != "BuildBox" || !merged[1].Standalone || merged[1].SessionID != "sess-standalone" || merged[1].Status != CtrlWorking {
		t.Errorf("merged[1] = %+v, want BuildBox standalone running session", merged[1])
	}
	if merged[2].HostID != "" || merged[2].EmployeeID != "ken" || merged[2].Status != CtrlIdle {
		t.Errorf("merged[2] = %+v, want local Ken idle", merged[2])
	}
}
