//go:build !js

package server

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// buildNotificationAction ports Cindy's notification action rules: a finished session's notification offers a reply; a waiting session's offers Allow once / Deny, or a question's options, only while exactly one request waits, so a press cannot answer a different one. A permission also needs a plain operation (a command or a file path) short enough to show in full, not high-risk and not flagged by auto mode; a question needs to be a single, single-choice one, and its options show as buttons only within the button limits, else it offers only a reply. Errors and plan reviews offer nothing.
func buildNotificationAction(a protocol.SessionSnapshot, reason string) *protocol.NotificationAction {
	switch reason {
	case protocol.AttentionFinished:
		return &protocol.NotificationAction{Kind: protocol.NotificationActionReply}
	case protocol.AttentionPermission:
	default:
		return nil
	}
	if len(a.PendingPermissions)+len(a.PendingQuestions) != 1 {
		return nil
	}
	if len(a.PendingPermissions) == 1 {
		p, op, ok := protocol.GlanceablePermission(a)
		if !ok {
			return nil
		}
		return &protocol.NotificationAction{Kind: protocol.NotificationActionPermission, RequestID: p.ID, OperationText: op}
	}
	q := a.PendingQuestions[0]
	if q.Kind != "question" || len(q.Questions) != 1 || q.Questions[0].MultiSelect {
		return nil
	}
	act := &protocol.NotificationAction{Kind: protocol.NotificationActionQuestion, RequestID: q.ID, OptionsOnly: q.Questions[0].OptionsOnly}
	opts := q.Questions[0].Options
	if len(opts) == 0 || len(opts) > protocol.NotificationActionMaxOptions {
		return act
	}
	labels := make([]string, 0, len(opts))
	for _, o := range opts {
		if o.Label == "" || utf8.RuneCountInString(o.Label) > protocol.NotificationActionMaxOptionRunes {
			return act
		}
		labels = append(labels, o.Label)
	}
	act.Options = labels
	return act
}

// withNotificationAction attaches the action a session's notification may carry. A permission's body becomes the tool and its full operation, verbatim, so what the user reads is exactly what Allow once allows.
func withNotificationAction(n protocol.AttentionNotification, a protocol.SessionSnapshot, reason string) protocol.AttentionNotification {
	act := buildNotificationAction(a, reason)
	if act == nil {
		return n
	}
	n.Action = act
	if act.Kind == protocol.NotificationActionPermission {
		n.Body = act.OperationText
		if tool := a.PendingPermissions[0].ToolName; tool != "" {
			n.Body = protocol.ToolLabel(tool) + " - " + act.OperationText
		}
	}
	return n
}

// --- Push retirement ---

// What a pushed notification is about begins with one of these.
const (
	pushedSession  = "session:"
	pushedTerminal = "terminal:"
)

// pushedNotifications are the notifications that went out as pushes, by what they are about: "session:<id>" or "terminal:<id>". They lie in the store as well, because sessions and terminals outlive the daemon that sent them.
type pushedNotifications struct {
	mu     sync.Mutex
	byWhat map[string]store.PushedNotification
}

// notePushed remembers that a push went out for target under notificationID, so the push can be retired once the attention clears.
func (d *Daemon) notePushed(target, notificationID, reason string) {
	n := store.PushedNotification{Target: target, ID: notificationID, Reason: reason, At: time.Now().UTC()}
	d.pushed.mu.Lock()
	defer d.pushed.mu.Unlock()
	if err := d.store.SavePushedNotification(n); err != nil {
		d.logger().Warn("a notification stays on the phones if the daemon restarts before it is settled", "target", target, "err", err)
	}
	if d.pushed.byWhat == nil {
		d.pushed.byWhat = make(map[string]store.PushedNotification)
	}
	d.pushed.byWhat[target] = n
}

// recallPushed takes up what the previous daemon pushed. A terminal that outlived it gets back the attention that its notification is about, so that what settles it now is what settled it before.
func (d *Daemon) recallPushed() {
	list, err := d.store.PushedNotifications()
	if err != nil {
		d.logger().Warn("notifications of the previous daemon may stay on the phones", "err", err)
		return
	}
	d.pushed.mu.Lock()
	defer d.pushed.mu.Unlock()
	d.pushed.byWhat = make(map[string]store.PushedNotification, len(list))
	for _, n := range list {
		d.pushed.byWhat[n.Target] = n
		if id, ok := strings.CutPrefix(n.Target, pushedTerminal); ok {
			d.terminals.RestoreAttention(id, n.Reason, n.At)
		}
	}
}

// retireSettledPushes retires what was settled while no daemon could say so: the session or terminal ended with the previous daemon, or that one closed before it sent the dismissal.
func (d *Daemon) retireSettledPushes() {
	d.pushed.mu.Lock()
	targets := slices.Collect(maps.Keys(d.pushed.byWhat))
	d.pushed.mu.Unlock()
	for _, target := range targets {
		if id, ok := strings.CutPrefix(target, pushedTerminal); ok {
			if info, ok := d.terminals.Get(id); !ok || !info.Active {
				d.retirePush(target)
			}
			continue
		}
		id := strings.TrimPrefix(target, pushedSession)
		snap, ok := d.sessions.Get(id)
		if !ok {
			snap = protocol.SessionSnapshot{ID: id}
		}
		d.retireSessionPush(snap)
	}
}

// retireSessionPush sends push devices a dismissal for the session's pushed notification once the session no longer needs attention: its finish was read or its permission or question answered, on any client.
func (d *Daemon) retireSessionPush(snap protocol.SessionSnapshot) {
	if !snap.AttentionRequired {
		d.retirePush(pushedSession + snap.ID)
	}
}

// retireTerminalPush is retireSessionPush for a terminal whose attention cleared.
func (d *Daemon) retireTerminalPush(terminalID string) { d.retirePush(pushedTerminal + terminalID) }

// retirePush sends the dismissal of the notification pushed for target, if one was, and forgets it afterwards. A closing daemon leaves it to the next one.
func (d *Daemon) retirePush(target string) {
	d.pushed.mu.Lock()
	defer d.pushed.mu.Unlock()
	n, ok := d.pushed.byWhat[target]
	if ok && d.goAttention(func() { d.dismissPush(n) }) {
		delete(d.pushed.byWhat, target)
	}
}

func (d *Daemon) dismissPush(n store.PushedNotification) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = d.hub.SendDismissPush(ctx, n.ID, map[string]any{"serverId": d.cfgMgr.ServerID()})
	if err := d.store.DeletePushedNotification(n); err != nil {
		d.logger().Warn("a dismissed notification is dismissed again after a restart", "target", n.Target, "err", err)
	}
}
