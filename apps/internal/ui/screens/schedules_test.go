//go:build !js

package screens

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startSchedules(t *testing.T, ready func(*fakehost.Host)) *fakehost.App {
	t.Helper()
	return fakehost.Start(t, ready, func(cx *core.Scope, s *state.AppState) core.Node {
		actions, body := schedulesTab(cx, s)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{actions, body}}
	})
}

// TestANewScheduleHasAFolder makes schedules with and without an open workspace. Without one it runs in a project, not wherever the daemon was started.
func TestANewScheduleHasAFolder(t *testing.T) {
	open := []protocol.Workspace{{ID: "ws", Title: "fix", Cwd: "/work/shop-fix", ProjectID: "p1"}}
	for _, c := range []struct {
		name       string
		workspaces []protocol.Workspace
		choose     string
		folder, ws string
	}{
		{name: "no workspace is open", folder: "/work/shop"},
		{name: "a workspace is open", workspaces: open, folder: "/work/shop-fix", ws: "ws"},
		{name: "another project is chosen", workspaces: open, choose: "id:sched-folder-1", folder: "/work/site"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := startSchedules(t, func(h *fakehost.Host) {
				h.Answer(protocol.MsgScheduleCreateReq, func(raw json.RawMessage) (any, string) { return raw, "" })
			})
			r.State.Projects.Set([]protocol.Project{{ID: "p1", Name: "shop", Path: "/work/shop"}, {ID: "p2", Name: "site", Path: "/work/site"}})
			r.State.Workspaces.Set(c.workspaces)
			if c.workspaces != nil {
				r.State.SelectedWorkspaceID.Set("ws")
			}
			r.Press("id:schedules-new-btn")
			r.WaitFor("id:sched-folder", 5*time.Second)
			if c.choose != "" {
				r.Press("id:sched-folder")
				r.WaitFor(c.choose, 5*time.Second)
				r.Press(c.choose)
			}
			r.Type("id:sched-name", "Nightly")
			r.Type("id:sched-prompt", "look")
			r.Press("id:sched-create-submit")
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgScheduleCreateReq)) > 0 })
			var sc protocol.Schedule
			if err := json.Unmarshal(r.Host.Got(protocol.MsgScheduleCreateReq)[0], &sc); err != nil {
				t.Fatal(err)
			}
			if sc.Cwd != c.folder || sc.WorkspaceID != c.ws {
				t.Errorf("the schedule runs in %q of the workspace %q, want %q of %q", sc.Cwd, sc.WorkspaceID, c.folder, c.ws)
			}
		})
	}
}

// TestTheRunsOfAScheduleAreInItsCard opens the runs of the first schedule of a long list, which were below the last one before.
func TestTheRunsOfAScheduleAreInItsCard(t *testing.T) {
	var list []protocol.Schedule
	for i := range 12 {
		list = append(list, protocol.Schedule{ID: fmt.Sprintf("s%d", i), Name: fmt.Sprintf("Schedule %d", i), Prompt: "look", Cron: "0 9 * * *"})
	}
	var runs []protocol.ScheduleRun
	r := startSchedules(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgScheduleListReq, list)
		h.Answer(protocol.MsgScheduleLogsReq, func(json.RawMessage) (any, string) { return runs, "" })
	})
	r.State.Schedules.Set(list)
	r.WaitFor("id:schedule-card-s0", 5*time.Second)
	r.Press("id:schedule-card-s0 >> text:Sessions")
	r.WaitFor("id:schedule-card-s0 >> text:No runs yet", 5*time.Second)
	r.Press("id:schedule-card-s0 >> text:Sessions")
	r.WaitForGone("id:schedule-runs-s0", 5*time.Second)

	runs = []protocol.ScheduleRun{{ID: "r1", ScheduleID: "s0", Status: protocol.ScheduleRunFailed, Error: "the disk is full", StartedAt: time.Now()}}
	r.Press("id:schedule-card-s0 >> text:Sessions")
	r.WaitFor("id:schedule-card-s0 >> text:the disk is full", 5*time.Second)
	r.Press("id:schedule-card-s1 >> text:Sessions")
	r.WaitForGone("id:schedule-runs-s0", 5*time.Second)
}

func TestAScheduleIsDeletedAfterAsking(t *testing.T) {
	r := fakehost.Start(t, func(*fakehost.Host) {}, func(cx *core.Scope, s *state.AppState) core.Node {
		return scheduleCard(cx, s, func() protocol.Schedule { return protocol.Schedule{ID: "morning", Name: "Morning"} }, func(protocol.Schedule) {})
	})
	r.WaitUntil(5*time.Second, func() bool { return r.State.ConnStatus.GetUntracked() == "connected" })
	r.Press("label:Delete")
	r.WaitFor("id:schedule-delete-dialog", 3*time.Second)
	if n := len(r.Host.Got(protocol.MsgScheduleDeleteReq)); n != 0 {
		t.Fatalf("asked %d times to delete before the user said so", n)
	}
	r.Press("id:schedule-delete-confirm")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgScheduleDeleteReq)) == 1 })
}

// TestADroppedDeliverySaysWhy reads the badges of the delivery log: an event that was dropped while it waited is not shown as started.
func TestADroppedDeliverySaysWhy(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, _ *state.AppState) core.Node {
		var rows []core.Node
		for _, d := range []protocol.HookDelivery{
			{Result: protocol.WebhookResultQueued},
			{Result: protocol.WebhookResultIgnored},
			{Result: protocol.WebhookResultIgnored, Dropped: protocol.WebhookDroppedRunLimit},
			{Result: protocol.WebhookResultIgnored, Dropped: protocol.WebhookDroppedPaused},
			{Result: protocol.WebhookResultIgnored, Dropped: protocol.WebhookDroppedCompleted},
		} {
			text, _ := deliveryBadge(cx, d)
			rows = append(rows, core.Text{Content: text})
		}
		return core.View{Children: rows}
	})
	for _, want := range []string{"Started", "Paused", "Dropped: run limit", "Dropped: paused", "Dropped: ended"} {
		r.WaitFor("text:"+want, 5*time.Second)
	}
}

// A schedule says when it runs in the words of the choice it was made with, and with its cron expression when there is none.
func TestAScheduleSaysItsCadenceInWords(t *testing.T) {
	r := fakehost.Start(t, func(*fakehost.Host) {}, func(cx *core.Scope, s *state.AppState) core.Node {
		var cards core.Group
		for i, sc := range []protocol.Schedule{{Cron: "0 9 * * 1-5"}, {Cron: "0 9 * * *", Timezone: "Asia/Tokyo"}, {Cron: "5 4 * * *"}} {
			sc.ID, sc.Name = fmt.Sprintf("s%d", i), "Check"
			cards = append(cards, scheduleCard(cx, s, func() protocol.Schedule { return sc }, func(protocol.Schedule) {}))
		}
		return cards
	})
	for i, want := range []string{"Weekdays 9:00", "Daily 9:00 (Asia/Tokyo)", "5 4 * * *"} {
		if sel := fmt.Sprintf("id:schedule-card-s%d >> text:%s", i, want); !r.Exists(sel) {
			t.Errorf("no view matches %s", sel)
		}
	}
}
