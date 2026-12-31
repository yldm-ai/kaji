package state

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AutomationAlert is an alert of the active host or of a remote one.
type AutomationAlert struct {
	protocol.AutomationAlert
	// Kind is AttentionPermission, AttentionFailed, or AttentionQuestion for a bot without a project.
	Kind AttentionKind
	// HostID is the remote host the alert comes from, "" for the active host, and Offline says that the app does not reach that host.
	HostID  string
	Offline bool
}

func automationAlertOn(hostID string, offline bool, a protocol.AutomationAlert) AutomationAlert {
	kind := AttentionFailed
	if a.Reason == protocol.AttentionPermission {
		kind = AttentionPermission
	} else if a.Automation == protocol.AutomationBot {
		kind = AttentionQuestion
	}
	return AutomationAlert{AutomationAlert: a, Kind: kind, HostID: hostID, Offline: offline}
}

// CanDismiss reports whether the user can tick the alert off. What waits for an approval stays until it is answered.
func (a AutomationAlert) CanDismiss() bool { return a.Kind != AttentionPermission }

// Detail is what the alert says below its name.
func (a AutomationAlert) Detail(cx *core.Scope) string {
	if a.Automation == protocol.AutomationBot {
		return locales.BotsHeld(cx, a.Text)
	}
	return a.Text
}

// Key identifies the alert in a list. Every waiting run needs an answer of its own.
func (a AutomationAlert) Key() string {
	key := a.Automation + ":" + a.ID
	if a.HostID != "" {
		key = a.HostID + ":" + key
	}
	if a.Kind == AttentionPermission {
		key += ":" + a.RunID
	}
	return key
}

// mergeAutomationAlerts are the alerts of the active host and those of the hosts, in the order of one list. A host the app does not reach keeps the last ones it told.
func mergeAutomationAlerts(local []protocol.AutomationAlert, hosts []RemoteHost) []AutomationAlert {
	var out []AutomationAlert
	for _, a := range local {
		out = append(out, automationAlertOn("", false, a))
	}
	for i := range hosts {
		for _, a := range hosts[i].Alerts {
			out = append(out, automationAlertOn(hosts[i].ID, hosts[i].Status == RemoteOffline, a))
		}
	}
	slices.SortStableFunc(out, func(a, b AutomationAlert) int {
		return protocol.CompareAutomationAlerts(a.AutomationAlert, b.AutomationAlert)
	})
	return out
}

// localAutomationAlerts are the alerts of the active host (tracked).
func (s *AppState) localAutomationAlerts() []protocol.AutomationAlert {
	return protocol.AutomationAlerts(s.Schedules.Get(), s.WorkflowRuns.Get(), s.Bots.Bots.Get())
}

// AutomationAlerts are the alerts of every host (tracked).
func (s *AppState) AutomationAlerts() []AutomationAlert {
	return mergeAutomationAlerts(s.localAutomationAlerts(), s.RemoteHosts())
}

// ScopedAutomationAlerts are the alerts of the hosts Home's list is narrowed to (tracked).
func (s *AppState) ScopedAutomationAlerts() []AutomationAlert {
	takesLocal, hosts := ScopeHosts(s.Home.HostFilter.Get(), s.ActiveHostID.Get(), s.RemoteHosts())
	var local []protocol.AutomationAlert
	if takesLocal {
		local = s.localAutomationAlerts()
	}
	return mergeAutomationAlerts(local, hosts)
}

// OpenAutomationAlert shows the automation a is about, on the host it belongs to, which ends the alert of a failure. For a bot without a project it shows where to choose one, which ends that alert.
func (s *AppState) OpenAutomationAlert(a AutomationAlert) {
	if a.HostID == "" && a.Automation == protocol.AutomationBot {
		s.Bots.ActiveTab.Set(BotTabAccess)
		s.Bots.SelectBot(a.ID)
		return
	}
	if a.HostID == "" {
		s.DismissAutomationAlert(a)
		s.openAutomation(a.Automation)
		return
	}
	s.onRemoteHost(a.HostID, func() {
		a.HostID = ""
		s.OpenAutomationAlert(a)
	})
}

// onRemoteHost makes remote host id the active one and runs open once the app is connected to it.
func (s *AppState) onRemoteHost(id string, open func()) {
	h, ok := s.RemoteSessions.GetUntracked()[id]
	var entry HostEntry
	if ok {
		entry, ok = s.remoteHostEntry(h)
	}
	if !ok {
		s.NotifyInfo(locales.NotifyTargetNotFound(s.Scope, cmp.Or(h.Name, id)))
		return
	}
	s.switchHost(entry, func() bool {
		if s.ActiveHostID.GetUntracked() != entry.ID || s.ConnStatus.GetUntracked() != "connected" {
			return false
		}
		open()
		return true
	})
}

// openAutomationNotice shows where the automation of notification id is, on the computer that sent it.
func (s *AppState) openAutomationNotice(id string, opened func()) {
	kind, _, _ := strings.Cut(strings.TrimPrefix(id, "automation:"), ":")
	open := func() {
		s.openAutomation(kind)
		opened()
	}
	host := s.automationNotices[id]
	if host == "" {
		// The notification is from before the app was started, so the alerts tell where it came from.
		alerts := core.Untracked(s.Scope, s.AutomationAlerts)
		if i := slices.IndexFunc(alerts, func(a AutomationAlert) bool { return protocol.AutomationNotificationID(a.Automation, a.ID) == id }); i >= 0 {
			host = alerts[i].HostID
		}
	}
	if host != "" && host != s.ActiveHostID.GetUntracked() {
		s.onRemoteHost(host, open)
		return
	}
	open()
}

func (s *AppState) openAutomation(kind string) {
	tab := AutomationsSchedules
	if kind == protocol.AutomationWorkflow {
		tab = AutomationsWorkflows
	}
	s.OpenAutomations(tab)
}

// DismissAutomationAlert tells the host that the user has seen it, if CanDismiss.
func (s *AppState) DismissAutomationAlert(a AutomationAlert) {
	if !a.CanDismiss() {
		return
	}
	req := protocol.AutomationSeenRequest{WorkflowID: a.ID}
	switch a.Automation {
	case protocol.AutomationSchedule:
		req = protocol.AutomationSeenRequest{ScheduleID: a.ID}
	case protocol.AutomationBot:
		req = protocol.AutomationSeenRequest{BotID: a.ID, Address: a.RunID}
	}
	send := func(ctx context.Context) error {
		cl := s.Client()
		if cl == nil {
			return errNotConnected
		}
		return cl.MarkAutomationSeen(ctx, req)
	}
	if a.HostID != "" {
		h, ok := s.RemoteSessions.GetUntracked()[a.HostID]
		if !ok {
			return
		}
		send = func(ctx context.Context) error {
			return s.callRemoteHost(ctx, h, protocol.MsgAutomationSeenReq, req, nil)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteSessionsTimeout)
		defer cancel()
		err := send(ctx)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
			} else if a.HostID != "" {
				s.pollRemoteAlerts(a.HostID)
			}
		})
	}()
}

// remoteAlertsPoll is where the reading of one remote host's alerts stands; the UI goroutine owns it.
type remoteAlertsPoll struct {
	tried time.Time
	busy  bool
	// again is set when the alerts changed while they were being read.
	again bool
}

// pollDueRemoteAlerts reads the alerts of every remote host the app reaches again, remoteSessionsPoll after the last time. No host streams them to an app that shows another one.
func (s *AppState) pollDueRemoteAlerts(hosts []RemoteHost, now time.Time) {
	for i := range hosts {
		p := s.remoteSessions.alerts[hosts[i].ID]
		if !core.Untracked(s.Scope, func() bool { return s.asks(hosts[i]) }) || p != nil && (p.busy || now.Sub(p.tried) < remoteSessionsPoll) {
			continue
		}
		s.pollRemoteAlerts(hosts[i].ID)
	}
}

// pollRemoteAlerts reads the alerts of remote host id. A daemon that does not know the request has none to show, and one that does not answer keeps those it had; its workspaces are listed on their own either way.
func (s *AppState) pollRemoteAlerts(id string) {
	h, ok := s.RemoteSessions.GetUntracked()[id]
	if !ok {
		return
	}
	p := s.remoteSessions.alerts[id]
	if p == nil {
		p = &remoteAlertsPoll{}
		s.remoteSessions.alerts[id] = p
	}
	if p.busy {
		p.again = true
		return
	}
	p.busy, p.tried = true, s.Scope.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteSessionsTimeout)
		defer cancel()
		var alerts []protocol.AutomationAlert
		err := s.callRemoteHost(ctx, h, protocol.MsgAutomationAlertsReq, nil, &alerts)
		s.Scope.Post(func() {
			p.busy = false
			if p.again {
				p.again = false
				s.pollRemoteAlerts(id)
				return
			}
			if err != nil || slices.Equal(alerts, s.RemoteSessions.GetUntracked()[id].Alerts) {
				return
			}
			s.updateRemoteHost(id, func(h *RemoteHost) { h.Alerts = alerts })
		})
	}()
}

// automationsWaiting is how many runs of workflows wait for an approval, on every host the app reaches (tracked).
func (s *AppState) automationsWaiting() int {
	n := 0
	for _, r := range s.WorkflowRuns.Get() {
		if r.Status == "waiting_gate" {
			n++
		}
	}
	for _, h := range s.RemoteHosts() {
		if h.Status == RemoteOffline {
			continue
		}
		for i := range h.Alerts {
			if h.Alerts[i].Reason == protocol.AttentionPermission {
				n++
			}
		}
	}
	return n
}

// handleAutomationAttention shows the OS notification of a schedule, a workflow or the budget of the day the daemon picked this client for, when the user's preferences take it.
func (s *AppState) handleAutomationAttention(ev protocol.AutomationAttentionEvent) {
	s.handleAutomationAttentionOn("", ev)
}

func (s *AppState) handleAutomationAttentionOn(hostID string, ev protocol.AutomationAttentionEvent) {
	if !ev.ShouldNotify || !s.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "automation", Reason: ev.Reason}) {
		return
	}
	if s.isActiveBackgroundHost(hostID) {
		return
	}
	title := locales.NotifyTitleAutomationFailed(s.Scope)
	switch {
	case ev.Reason == protocol.AttentionPermission:
		title = locales.NotifyTitleAutomationApproval(s.Scope)
	case ev.Kind == protocol.AutomationBudget && ev.Spend != nil:
		title = locales.NotifyTitleAutomationBudget(s.Scope)
		ev.Body = locales.NotifyBodyAutomationBudget(s.Scope, fmt.Sprintf("$%.2f", ev.Spend.SpentUSD), fmt.Sprintf("$%.2f", ev.Spend.LimitUSD))
	}
	if name := strings.TrimSpace(ev.Name); name != "" {
		title += " · " + name
	}
	if hostID != "" {
		if h, ok := s.RemoteSessions.GetUntracked()[hostID]; ok && strings.TrimSpace(h.Name) != "" {
			title = strings.TrimSpace(h.Name) + " · " + title
		}
	}
	id := protocol.AutomationNotificationID(ev.Kind, ev.ID)
	if s.automationNotices == nil {
		s.automationNotices = map[string]string{}
	}
	s.automationNotices[id] = cmp.Or(hostID, s.ActiveHostID.GetUntracked())
	s.showNotification(core.Notification{ID: id, Title: title, Body: ev.Body}, nil)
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
