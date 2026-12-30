package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// openWorkflowRuns knows which runs of this daemon wait for an approval, by the ID of the run.
type openWorkflowRuns struct {
	mu      sync.Mutex
	waiting map[string]bool
}

// waits notes the state of run and reports whether it began to wait just now. A run that this daemon finds waiting was told of by the one before it.
func (o *openWorkflowRuns) waits(run protocol.WorkflowRun) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if run.FinishedAt != nil {
		delete(o.waiting, run.ID)
		return false
	}
	if o.waiting == nil {
		o.waiting = make(map[string]bool)
	}
	was, known := o.waiting[run.ID]
	now := run.Status == "waiting_gate"
	o.waiting[run.ID] = now
	return now && known && !was
}

// noteWorkflowRun tells the user of a run that waits for an approval, and of the first failure of a workflow since they looked.
func (d *Daemon) noteWorkflowRun(run protocol.WorkflowRun) {
	ev := protocol.AutomationAttentionEvent{Kind: protocol.AutomationWorkflow, ID: run.WorkflowID, RunID: run.ID, Name: run.Name}
	switch {
	case d.openRuns.waits(run):
		ev.Reason = protocol.AttentionPermission
		if run.PendingGate != nil {
			ev.Body = run.PendingGate.Prompt
		}
	case run.Unseen:
		if unseen, err := d.store.ListUnseenWorkflowRuns(run.WorkflowID); err != nil || len(unseen) != 1 {
			return
		}
		ev.Reason, ev.Body = protocol.AttentionError, run.Error
	default:
		return
	}
	d.dispatchAutomationAttention("", ev)
}

// noteScheduleTrouble tells the user of a schedule that got into trouble.
func (d *Daemon) noteScheduleTrouble(sc protocol.Schedule) {
	if sc.Trouble == nil {
		return
	}
	d.dispatchAutomationAttention(sc.WorkspaceID, protocol.AutomationAttentionEvent{
		Kind: protocol.AutomationSchedule, ID: sc.ID, RunID: sc.Trouble.RunID, Name: sc.Name, Reason: protocol.AttentionError, Body: sc.Trouble.Error,
	})
}

// noteBudgetReached tells the user that the automations used up their budget of the day.
func (d *Daemon) noteBudgetReached() {
	spend := d.sessions.AutomationSpend()
	d.dispatchAutomationAttention("", protocol.AutomationAttentionEvent{
		Kind: protocol.AutomationBudget, ID: spend.Day, Reason: protocol.AttentionBudget, Spend: &spend,
		Body: fmt.Sprintf("They spent $%.2f of $%.2f. What is at work finishes, and everything else goes on tomorrow.", spend.SpentUSD, spend.LimitUSD),
	})
}

// automationAlerts are the schedules, workflows and bots that need the user.
func (d *Daemon) automationAlerts() ([]protocol.AutomationAlert, error) {
	schedules, err := d.store.ListSchedules()
	if err != nil {
		return nil, err
	}
	open, err := d.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		return nil, err
	}
	unseen, err := d.store.ListUnseenWorkflowRuns("")
	if err != nil {
		return nil, err
	}
	bots, err := d.store.ListBots()
	if err != nil {
		return nil, err
	}
	return protocol.AutomationAlerts(schedules, append(open, unseen...), bots), nil
}

// markAutomationSeen ends what a schedule or a workflow has to tell about its last runs, or a bot about what it holds.
func (d *Daemon) markAutomationSeen(req protocol.AutomationSeenRequest) error {
	switch {
	case req.ScheduleID != "":
		return d.schedules.MarkSeen(req.ScheduleID)
	case req.WorkflowID != "":
		return d.workflows.MarkSeen(req.WorkflowID)
	case req.BotID != "" && req.Address != "":
		return d.bots.SettleHeld(req.BotID, req.Address)
	}
	return errors.New("a schedule, a workflow or a bot with an address is required")
}

// dispatchAutomationAttention sends ev to the clients, one of which shows it, or as a push notification when nobody is at one.
func (d *Daemon) dispatchAutomationAttention(workspaceID string, ev protocol.AutomationAttentionEvent) {
	ev.ServerID = d.cfgMgr.ServerID()
	ev.Title = "Automation failed"
	switch ev.Reason {
	case protocol.AttentionPermission:
		ev.Title = "Automation needs approval"
	case protocol.AttentionBudget:
		ev.Title = "Automations used up their budget of the day"
	}
	if ev.Name != "" {
		ev.Title += " · " + ev.Name
	}
	redacted := redactNotification(d.secretRedactor(workspaceID), protocol.AttentionNotification{Title: ev.Title, Body: ev.Body})
	ev.Title, ev.Body = redacted.Title, redacted.Body

	aud := d.attentionAudience(protocol.MsgAutomationAttentionEvent)
	kind := protocol.NotificationKind{Kind: "automation", Reason: ev.Reason}
	plan := computeAudienceNotificationPlan(aud, nil, true, time.Now())
	plan = withAudienceInAppFallback(plan, aud, func() bool { return d.hub.HasAttentionPushTarget(kind) })
	if plan.shouldPush {
		data := map[string]any{"serverId": ev.ServerID, "automation": ev.Kind, "automationId": ev.ID, "notificationId": protocol.AutomationNotificationID(ev.Kind, ev.ID)}
		d.goAttention(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = d.hub.SendAttentionPush(ctx, protocol.AttentionNotification{Title: ev.Title, Body: ev.Body, Data: data}, kind)
		})
	}
	if len(aud) == 0 {
		return
	}
	var frameNotify, frameSilent []byte
	needNotify := plan.inAppRecipient >= 0 && plan.inAppRecipient < len(aud)
	needSilent := len(aud) > 1 || !needNotify
	if needNotify {
		ev.ShouldNotify = true
		frameNotify, _ = marshalSessionEvent(protocol.MsgAutomationAttentionEvent, &ev)
	}
	if needSilent {
		ev.ShouldNotify = false
		frameSilent, _ = marshalSessionEvent(protocol.MsgAutomationAttentionEvent, &ev)
	}
	for i := range aud {
		frame := frameSilent
		if i == plan.inAppRecipient {
			frame = frameNotify
		}
		if len(frame) > 0 {
			aud[i].client.enqueue(websocket.MessageText, frame)
		}
	}
}

// handleAutomationAttentionRPC lists the automations that want the user's attention and notes the ones the user has seen.
func (d *Daemon) handleAutomationAttentionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgAutomationSeenReq:
		var req protocol.AutomationSeenRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		d.sendSessionReply(client, protocol.MsgAutomationSeenResp, sm.RequestID, map[string]bool{"seen": true}, d.markAutomationSeen(req))
		return true

	case protocol.MsgAutomationAlertsReq:
		alerts, err := d.automationAlerts()
		d.sendSessionReply(client, protocol.MsgAutomationAlertsResp, sm.RequestID, alerts, err)
		return true
	}
	return false
}
