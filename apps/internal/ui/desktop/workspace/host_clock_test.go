//go:build !js

package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestElapsedTimesAreOnTheHostsClock has background work and a goal that began five minutes ago on hosts whose clocks are off.
func TestElapsedTimesAreOnTheHostsClock(t *testing.T) {
	for name, ahead := range map[string]time.Duration{"ahead": 10 * time.Minute, "behind": -10 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			began := time.Now().Add(ahead - 5*time.Minute - 10*time.Second)
			r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
				return core.Show{When: func() bool { return s.Session("clock") != nil && s.Session("busy") != nil }, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						backgroundWorkPanel(cx, s, func() []protocol.BackgroundWorkItem {
							return []protocol.BackgroundWorkItem{{ID: "tests", Description: "Run the tests", StartedAt: began}}
						}),
						goalChip(cx, s, func() string { return "busy" }),
					}
				}}
			}, fakehost.RealTime())
			r.SetClock(ahead)
			r.Host.Push(protocol.MsgSessionUpdateEvent, protocol.SessionSnapshot{ID: "busy", Sequence: 1, Goal: &protocol.SessionGoal{Objective: "Ship it", Status: protocol.GoalActive, StartedAt: began}})
			r.WaitFor("id:goal-chip-progress", 5*time.Second)
			if got := r.Find("id:goal-chip-progress").Text; !strings.Contains(got, " · 5m") {
				t.Errorf("the goal says %q after five minutes", got)
			}
			if !r.Exists("id:track-panel-background >> text:/· 5m/") {
				t.Error("the background work does not say five minutes")
			}
		})
	}
}

// TestArchivedSessionsAreOnTheHostsClock lists a conversation that was archived five minutes ago on hosts whose clocks are off.
func TestArchivedSessionsAreOnTheHostsClock(t *testing.T) {
	for name, ahead := range map[string]time.Duration{"ahead": 10 * time.Minute, "behind": -10 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			ended := time.Now().Add(ahead - 5*time.Minute - 10*time.Second)
			r := fakehost.Start(t, nil, archivedConversations, fakehost.RealTime())
			r.SetClock(ahead)
			r.Post(func() {
				r.State.Sessions.Set(append(r.State.Sessions.GetUntracked(), protocol.SessionSnapshot{ID: "old", WorkspaceID: "w", Title: "Fix the login", Archived: true, UpdatedAt: ended}))
				r.State.SelectedWorkspaceID.Set("w")
			})
			r.WaitFor("id:resume-old", 5*time.Second)
			if !r.Exists("id:resume-old >> text:5m") {
				t.Error("the conversation does not say five minutes")
			}
		})
	}
}
