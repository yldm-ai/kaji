package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A session that a usage limit stopped and that goes on by itself is at work everywhere: it asks nothing of the user, so no list calls it failed and no badge counts it. Without a continuation it stays a failure.
func TestAWaitForAResetCountsAsWork(t *testing.T) {
	now := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	stopped := func(resume bool) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: "s", WorkspaceID: "w", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UpdatedAt: now,
			UsageLimit: &protocol.SessionUsageLimit{RunID: "r", ResetAt: &reset, AutoResume: resume}}
	}
	workspaces := []protocol.Workspace{{ID: "w", UpdatedAt: now}}
	for _, c := range []struct {
		name              string
		resume            bool
		home, list, inbox string
		mood              PetMood
		badge             int
	}{
		{"goes on by itself", true, HomeWorking, InboxWorking, InboxWorking, PetWorking, 0},
		{"waits for the user", false, HomeFailed, InboxFailed, InboxNeedsYou, PetFailed, 1},
	} {
		a := stopped(c.resume)
		sessions := []protocol.SessionSnapshot{a}
		kind := RankWorkspace(workspaces[0], sessions, now).Kind
		if got := homeSection(kind); got != c.home || HomeSectionOrder[homeSectionIndex(kind)] != c.home {
			t.Errorf("%s: Home shows it under %q at %d, want %q", c.name, got, homeSectionIndex(kind), c.home)
		}
		if got := attentionInboxSection(kind, false); got != c.list {
			t.Errorf("%s: the sidebar shows it under %q, want %q", c.name, got, c.list)
		}
		if got := InboxSessionSection(a); got != c.inbox {
			t.Errorf("%s: the inbox shows it under %q, want %q", c.name, got, c.inbox)
		}
		if got := petMood(kind); got != c.mood {
			t.Errorf("%s: the pet's mood is %v, want %v", c.name, got, c.mood)
		}
		if got := BadgeCount(workspaces, sessions, now); got != c.badge {
			t.Errorf("%s: the badge counts %d, want %d", c.name, got, c.badge)
		}
	}
}
