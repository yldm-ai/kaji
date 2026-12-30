//go:build !js

package sessioncmd

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStateLabel(t *testing.T) {
	done := protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, LastSequence: 1}
	kept := done
	kept.Finish = &protocol.SessionFinish{Kept: &protocol.SessionKept{Cause: protocol.KeepUnpushed, Commits: 2}}
	archived := kept
	archived.Archived = true
	merged := done
	merged.Archived, merged.Finish = true, &protocol.SessionFinish{AutoArchived: true, MergedPR: 7}
	asked := done
	asked.Progress = &protocol.SessionProgress{Needs: []protocol.SessionNeed{{Kind: protocol.NeedInput, Text: "x"}}, Recheck: &protocol.SessionRecheck{Times: 2}}
	for want, a := range map[string]protocol.SessionSnapshot{
		"archived: pull request #7 is merged":     merged,
		"needs_input, checked again 2 of 3 times": asked,
		"done":                               done,
		"done, kept: 2 commits on no remote": kept,
		"archived":                           archived,
		"waiting_input":                      {Status: protocol.SessionStatusIdle},
	} {
		if got := stateLabel(a); got != want {
			t.Errorf("label = %q, want %q", got, want)
		}
	}
}

func TestActivityLabelOfAQuietSession(t *testing.T) {
	since := time.Now().Add(-12*time.Minute - 20*time.Second)
	a := protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, Activity: protocol.ActivityTesting}
	if got := activityLabel(a); got != "running tests" {
		t.Errorf("at work: %q", got)
	}
	a.QuietSince = &since
	if got := activityLabel(a); got != "quiet for 12m0s" {
		t.Errorf("quiet: %q", got)
	}
}

// What may need someone comes first and what is over last, whatever is newest.
func TestFilterSessionsSortsByState(t *testing.T) {
	now := time.Now()
	list := []protocol.SessionSnapshot{
		{ID: "done-old", Status: protocol.SessionStatusIdle, LastSequence: 1, CreatedAt: now.Add(-time.Hour)},
		{ID: "done-new", Status: protocol.SessionStatusIdle, LastSequence: 1, CreatedAt: now.Add(time.Hour)},
		{ID: "failed", Status: protocol.SessionStatusError, LastSequence: 1, CreatedAt: now},
		{ID: "unused", Status: protocol.SessionStatusIdle, CreatedAt: now},
		{ID: "running", Status: protocol.SessionStatusRunning, CreatedAt: now},
	}
	if got := ids(filterSessions(list, nil, sessionListOptions{global: true}, nil)); !slices.Equal(got, []string{"running", "unused", "failed", "done-new", "done-old"}) {
		t.Errorf("order = %v", got)
	}
	if got := ids(filterSessions(list, nil, sessionListOptions{global: true, status: protocol.HookStateWaitingInput}, nil)); !slices.Equal(got, []string{"unused"}) {
		t.Errorf("--status waiting_input = %v", got)
	}
}
