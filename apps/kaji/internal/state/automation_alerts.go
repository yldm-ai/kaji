package state

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AutomationAlert is a schedule or a workflow that failed while nobody looked, or that waits for an approval. No session of a workspace shows it.
type AutomationAlert struct {
	// Automation is protocol.AutomationSchedule or AutomationWorkflow, and ID its ID.
	Automation, ID, RunID string
	Name                  string
	// Kind is AttentionPermission or AttentionFailed.
	Kind AttentionKind
	// Text is what is asked, or the error.
	Text string
	At   time.Time
}

// Key identifies the alert in a list. Every waiting run needs an answer of its own.
func (a AutomationAlert) Key() string {
	if a.Kind == AttentionPermission {
		return a.Automation + ":" + a.ID + ":" + a.RunID
	}
	return a.Automation + ":" + a.ID
}

// AutomationAlerts are what the schedules and the runs of the workflows need the user for: what waits first, then the failures, the newest first. A workflow that failed several times is one alert.
func AutomationAlerts(schedules []protocol.Schedule, runs []protocol.WorkflowRun) []AutomationAlert {
	var out []AutomationAlert
	for i := range schedules {
		sc := &schedules[i]
		if t := sc.Trouble; t != nil {
			out = append(out, AutomationAlert{Automation: protocol.AutomationSchedule, ID: sc.ID, RunID: t.RunID, Name: cmp.Or(sc.Name, sc.ID), Kind: AttentionFailed, Text: t.Error, At: t.At})
		}
	}
	failed := map[string]int{}
	for i := range runs {
		r := &runs[i]
		a := AutomationAlert{Automation: protocol.AutomationWorkflow, ID: r.WorkflowID, RunID: r.ID, Name: cmp.Or(r.Name, r.WorkflowID), At: r.StartedAt}
		switch {
		case r.Status == "waiting_gate":
			a.Kind = AttentionPermission
			if r.PendingGate != nil {
				a.Text = r.PendingGate.Prompt
			}
			out = append(out, a)
		case r.Unseen:
			a.Kind, a.Text = AttentionFailed, r.Error
			if r.FinishedAt != nil {
				a.At = *r.FinishedAt
			}
			if at, ok := failed[a.ID]; !ok {
				failed[a.ID] = len(out)
				out = append(out, a)
			} else if a.At.After(out[at].At) {
				out[at] = a
			}
		}
	}
	slices.SortStableFunc(out, func(a, b AutomationAlert) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), b.At.Compare(a.At))
	})
	return out
}

// AutomationAlerts are the alerts of the active host (tracked).
func (s *AppState) AutomationAlerts() []AutomationAlert {
	return AutomationAlerts(s.Schedules.Get(), s.WorkflowRuns.Get())
}

// OpenAutomationAlert shows the automation a is about, which ends the alert of a failure.
func (s *AppState) OpenAutomationAlert(a AutomationAlert) {
	s.DismissAutomationAlert(a)
	s.openAutomation(a.Automation)
}

func (s *AppState) openAutomation(kind string) {
	tab := AutomationsSchedules
	if kind == protocol.AutomationWorkflow {
		tab = AutomationsWorkflows
	}
	s.OpenAutomations(tab)
}

// DismissAutomationAlert tells the host that the user has seen a failure. What waits for an approval stays until it is answered.
func (s *AppState) DismissAutomationAlert(a AutomationAlert) {
	cl := s.Client()
	if cl == nil || a.Kind != AttentionFailed {
		return
	}
	req := protocol.AutomationSeenRequest{WorkflowID: a.ID}
	if a.Automation == protocol.AutomationSchedule {
		req = protocol.AutomationSeenRequest{ScheduleID: a.ID}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := cl.MarkAutomationSeen(ctx, req); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// automationsWaiting is how many runs of workflows wait for an approval (tracked).
func (s *AppState) automationsWaiting() int {
	n := 0
	for _, r := range s.WorkflowRuns.Get() {
		if r.Status == "waiting_gate" {
			n++
		}
	}
	return n
}

// handleAutomationAttention shows the OS notification of a schedule or a workflow the daemon picked this client for, when the user's preferences take it.
func (s *AppState) handleAutomationAttention(ev protocol.AutomationAttentionEvent) {
	if !ev.ShouldNotify || !s.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "automation", Reason: ev.Reason}) {
		return
	}
	title := locales.NotifyTitleAutomationFailed(s.Scope)
	if ev.Reason == protocol.AttentionPermission {
		title = locales.NotifyTitleAutomationApproval(s.Scope)
	}
	if name := strings.TrimSpace(ev.Name); name != "" {
		title += " · " + name
	}
	s.showNotification(core.Notification{ID: protocol.AutomationNotificationID(ev.Kind, ev.ID), Title: title, Body: ev.Body}, nil)
}

// initAutomationNotices closes the OS notification of a schedule or a workflow once nothing of it needs the user, wherever that was settled.
func (s *AppState) initAutomationNotices(cx *core.Scope) {
	var live map[string]bool
	cx.Effect(func() {
		now := map[string]bool{}
		for _, a := range s.AutomationAlerts() {
			now[protocol.AutomationNotificationID(a.Automation, a.ID)] = true
		}
		cx.Untrack(func() {
			for id := range live {
				if !now[id] {
					cx.CloseNotification(id)
				}
			}
			live = now
		})
	})
}
