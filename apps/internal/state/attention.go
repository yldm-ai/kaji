package state

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// heartbeatInterval and activityHeartbeatThrottle follow Paseo's client-activity-tracker.
	heartbeatInterval         = 15 * time.Second
	activityHeartbeatThrottle = 5 * time.Second
)

// presenceTracker ports Paseo's client activity tracker: it remembers where the user looks and when they last acted, and builds the client_heartbeat the daemon routes notifications with.
type presenceTracker struct {
	mu                  sync.Mutex
	deviceType          string
	lastActivityAt      time.Time
	appVisible          bool
	visibilityChangedAt time.Time
	focusedSessionID    string
	focusedTerminalID   string
	// splitSessionID is the session the split pane shows beside the focused one.
	splitSessionID  string
	lastImmediateAt time.Time
	// kick asks the heartbeat loop for an immediate heartbeat. All heartbeats go out from that one loop so they reach the daemon in order and the latest presence wins.
	kick chan struct{}
}

func newPresenceTracker(deviceType string, visible bool, now time.Time) *presenceTracker {
	return &presenceTracker{deviceType: deviceType, lastActivityAt: now, appVisible: visible, visibilityChangedAt: now, kick: make(chan struct{}, 1)}
}

// recordActivity notes a user interaction and reports whether an immediate heartbeat is due (at most one per activityHeartbeatThrottle).
func (p *presenceTracker) recordActivity(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastActivityAt = now
	if now.Sub(p.lastImmediateAt) < activityHeartbeatThrottle {
		return false
	}
	p.lastImmediateAt = now
	return true
}

// recordInputAt notes the user's last input in any app, which the system's idle time gives; it only moves the last activity forward.
func (p *presenceTracker) recordInputAt(at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if at.After(p.lastActivityAt) {
		p.lastActivityAt = at
	}
}

// update applies the focused session/terminal and app visibility and reports whether anything changed. A focus change or the app coming back counts as user activity.
func (p *presenceTracker) update(sessionID, terminalID string, visible bool, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := false
	if p.focusedSessionID != sessionID || p.focusedTerminalID != terminalID {
		p.focusedSessionID, p.focusedTerminalID = sessionID, terminalID
		p.lastActivityAt = now
		changed = true
	}
	if p.appVisible != visible {
		p.appVisible = visible
		p.visibilityChangedAt = now
		if visible {
			p.lastActivityAt = now
		}
		changed = true
	}
	return changed
}

// setSplitSession applies the session the split pane shows and reports whether it changed, which counts as user activity as a focus change does.
func (p *presenceTracker) setSplitSession(sessionID string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.splitSessionID == sessionID {
		return false
	}
	p.splitSessionID = sessionID
	p.lastActivityAt = now
	return true
}

func (p *presenceTracker) heartbeat() protocol.ClientHeartbeat {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := p.visibilityChangedAt
	return protocol.ClientHeartbeat{
		DeviceType:             p.deviceType,
		FocusedSessionID:       p.focusedSessionID,
		SplitSessionID:         p.splitSessionID,
		FocusedTerminalID:      p.focusedTerminalID,
		LastActivityAt:         p.lastActivityAt.UTC(),
		AppVisible:             p.appVisible,
		AppVisibilityChangedAt: &changed,
	}
}

// backgroundHeartbeat reports this device's presence to a non-active computer: the user is present here, and never focused on a session or terminal of that computer.
func (p *presenceTracker) backgroundHeartbeat() protocol.ClientHeartbeat {
	hb := p.heartbeat()
	hb.FocusedSessionID = ""
	hb.SplitSessionID = ""
	hb.FocusedTerminalID = ""
	return hb
}

// attentionClearer ports Paseo's session attention controller: a session's unread finish or error clears when the user brings it on screen (or asks to), not merely because it finished while on screen.
type attentionClearer struct {
	focusedSessionID string
	pending          bool
	// inFlight are the sessions being marked as read.
	inFlight map[string]bool
}

// request asks to read the session on screen again, as Paseo's controller does when its input gains focus; observe performs it.
func (c *attentionClearer) request(focusedSessionID string) {
	if focusedSessionID != "" && focusedSessionID == c.focusedSessionID {
		c.pending = true
	}
}

// observe takes the session currently on screen ("" for none) and whether the client is ready to clear it; it returns the session to clear, or "".
func (c *attentionClearer) observe(focusedSessionID string, ready bool, session *protocol.SessionSnapshot) string {
	if focusedSessionID == "" {
		c.focusedSessionID, c.pending = "", false
		return ""
	}
	if focusedSessionID != c.focusedSessionID {
		c.focusedSessionID, c.pending = focusedSessionID, true
	}
	if !c.pending || !ready || session == nil {
		return ""
	}
	c.pending = false
	return c.start(session)
}

// start returns session as one being marked as read from now on, or "" when it has nothing to clear.
func (c *attentionClearer) start(session *protocol.SessionSnapshot) string {
	if !session.AttentionRequired || protocol.AttentionKind(session.AttentionReason) == protocol.AttentionPermission || c.inFlight[session.ID] {
		return ""
	}
	if c.inFlight == nil {
		c.inFlight = map[string]bool{}
	}
	c.inFlight[session.ID] = true
	return session.ID
}

// leave takes the session whose conversation the user just left on a phone and returns it when it has something to clear, or "". The conversation fills a phone's screen, so what arrived while it was open was seen, unlike at a desk the user may be away from.
func (c *attentionClearer) leave(session *protocol.SessionSnapshot) string {
	if session == nil {
		return ""
	}
	return c.start(session)
}

// initAttention binds notification preferences and starts presence reporting, attention clearing and the icon badge.
func (s *AppState) initAttention(cx *core.Scope) {
	s.NotificationPrefsPref = core.NewPersisted(cx, "kaji.notificationPreferences", "", core.PersistOptions{})
	s.NotificationSound = core.NewPersisted(cx, "kaji.notificationSound", true, core.PersistOptions{})
	s.NotifyFinishedEvery = core.NewPersisted(cx, "kaji.notify-finished-every", 0, core.PersistOptions{})
	deviceType := "desktop"
	switch cx.Env().Idiom() {
	case core.IdiomPhone, core.IdiomTablet:
		deviceType = "mobile"
	}
	s.presence = newPresenceTracker(deviceType, cx.Env().Lifecycle() != core.LifecycleBackground, time.Now())
	s.attnClear = &attentionClearer{}
	s.notifySound = &notificationSound{}
	s.QuestionDrafts = core.NewSignalFunc(cx, questionDraftMap{}, nil)
	s.QuestionAnswers = core.NewSignalFunc(cx, map[string]QuestionAnswer{}, nil)
	s.initNotificationRetirement(cx)
	s.initBadge(cx)
	s.initAutomationNotices(cx)

	focusedSession := func() string {
		if id := s.Home.quickOnScreen(); id != "" {
			return id
		}
		if s.ActiveNav.Get() != NavWorkspace {
			return ""
		}
		if s.ActivePane.Get() == PaneChat || s.SplitPane.Get() == PaneChat {
			return s.SelectedSessionID.Get()
		}
		return ""
	}
	focusedTerminal := func() string {
		if s.ActiveNav.Get() != NavWorkspace {
			return ""
		}
		if s.ActivePane.Get() == PaneTerminal || s.SplitPane.Get() == PaneTerminal || s.workbenchDock() {
			return s.ActiveTerminalID.Get()
		}
		return ""
	}

	// Report focus and visibility changes at once.
	cx.Effect(func() {
		sessionID, terminalID, splitID := focusedSession(), focusedTerminal(), s.presenceSplitSession()
		visible := cx.Env().Lifecycle() != core.LifecycleBackground || s.Home.quickOnScreen() != ""
		cx.Untrack(func() {
			now := time.Now()
			changed := s.presence.update(sessionID, terminalID, visible, now)
			if s.presence.setSplitSession(splitID, now) || changed {
				s.sendHeartbeat()
			}
		})
	})
	// Bringing a session on screen marks its finish or error as read; requested is true when the user works in the session's composer, which reads a finish that arrived while the session was already on screen (Paseo's clearOnInputFocus).
	acknowledgeFocusedSession := func(requested bool) {
		sessionID := focusedSession()
		visible := cx.Env().Lifecycle() != core.LifecycleBackground || s.Home.quickOnScreen() != ""
		ready := s.ConnStatus.Get() == "connected"
		var session *protocol.SessionSnapshot
		if sessionID != "" {
			list := s.Sessions.Get()
			if idx := s.sessionIdx.findSession(list, sessionID); idx >= 0 {
				session = &list[idx]
			}
		}
		if !visible {
			sessionID = ""
		}
		cx.Untrack(func() {
			if requested {
				s.attnClear.request(sessionID)
			}
			if id := s.attnClear.observe(sessionID, ready, session); id != "" {
				s.clearSessionAttentionAsync(id)
			}
		})
	}
	cx.Effect(func() { acknowledgeFocusedSession(false) })
	// The answer fills the quick task panel, so one that arrives while it shows was read.
	cx.Effect(func() {
		ag := s.Session(s.Home.quickOnScreen())
		if ag == nil || !ag.AttentionRequired || s.ConnStatus.Get() != "connected" {
			return
		}
		cx.Untrack(func() {
			if id := s.attnClear.start(ag); id != "" {
				s.clearSessionAttentionAsync(id)
			}
		})
	})
	if cx.Env().Idiom() == core.IdiomPhone {
		shown := ""
		cx.Effect(func() {
			sessionID := focusedSession()
			cx.Untrack(func() {
				left := shown
				shown = sessionID
				if left == "" || left == sessionID {
					return
				}
				if id := s.attnClear.leave(s.sessionUntracked(left)); id != "" {
					s.clearSessionAttentionAsync(id)
				}
			})
		})
	}
	// Typing a prompt is activity too, and reads the session on screen.
	cx.Effect(func() {
		_ = s.ComposerDraft.Get()
		cx.Untrack(func() {
			s.RecordUserActivity()
			acknowledgeFocusedSession(true)
		})
	})

	// The system's idle time counts input in other apps too, so a desktop user working in another app stays present (Paseo desktop's idle-time presence); each periodic heartbeat samples it for the next one.
	sampleIdleTime := func() {
		desktop.IdleTime(cx, func(idle time.Duration, available bool) {
			if available {
				s.presence.recordInputAt(time.Now().Add(-idle))
			}
		})
	}
	sampleIdleTime()

	stop := make(chan struct{})
	cx.Cleanup(func() { close(stop) })
	go func() {
		t := time.NewTicker(heartbeatInterval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				cx.Post(sampleIdleTime)
			case <-s.presence.kick:
			}
			s.writeHeartbeat()
		}
	}()
}

// RecordUserActivity notes that the user just interacted with the app, so notifications go to this device rather than to a phone, at once rather than at the next sample of the system's idle time.
func (s *AppState) RecordUserActivity() {
	if s.presence != nil && s.presence.recordActivity(time.Now()) {
		s.sendHeartbeat()
	}
}

// sendHeartbeat asks the heartbeat loop to report presence now, without blocking the caller.
func (s *AppState) sendHeartbeat() {
	if s.presence == nil {
		return
	}
	select {
	case s.presence.kick <- struct{}{}:
	default:
	}
}

// writeHeartbeat sends the current presence to the active daemon and wakes every background host session to report presence too; only the heartbeat loop calls it.
func (s *AppState) writeHeartbeat() {
	s.kickBackgroundHeartbeats()
	cl := s.Client()
	if cl == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = cl.SendClientHeartbeat(ctx, s.presence.heartbeat())
}

func (s *AppState) clearSessionAttentionAsync(sessionID string) {
	cl := s.Client()
	if cl == nil {
		delete(s.attnClear.inFlight, sessionID)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		sessions, err := cl.ClearSessionAttention(ctx, sessionID)
		s.Scope.Post(func() {
			delete(s.attnClear.inFlight, sessionID)
			if err != nil {
				if outboxRetryable(err) {
					// The connection was lost, so the session on screen is read once it is back.
					s.attnClear.request(sessionID)
				}
				return
			}
			for _, a := range sessions {
				s.upsertSession(a)
			}
		})
	}()
}

// WorkspaceStateBucket returns the workspace's most urgent session state (protocol.Bucket*), tracked.
func (s *AppState) WorkspaceStateBucket(workspaceID string) string {
	if s.wsSessionSummary != nil {
		if st, ok := s.wsSessionSummary.Get().idx.byWS[workspaceID]; ok {
			return st.bucket
		}
		return protocol.BucketDone
	}
	return protocol.WorkspaceStateBucket(s.Sessions.Get(), workspaceID)
}

// WorkspaceAttentionKind is the workspace's attention kind (WorkspaceAttention), tracked.
func (s *AppState) WorkspaceAttentionKind(w protocol.Workspace) AttentionKind {
	if s.wsSessionSummary != nil {
		if w.Archived {
			return AttentionIdle
		}
		if w.IsSnoozed(time.Now()) {
			return AttentionSnoozed
		}
		if st, ok := s.wsSessionSummary.Get().idx.byWS[w.ID]; ok {
			return st.kind
		}
		return AttentionIdle
	}
	kind, _, _ := WorkspaceAttention(w, s.Sessions.Get(), time.Now())
	return kind
}

// MarkWorkspaceRead clears the unread finishes and errors of every session in the workspace.
func (s *AppState) MarkWorkspaceRead(workspaceID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if _, err := cl.ClearWorkspaceAttention(ctx, workspaceID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// MarkWorkspaceUnread brings back the unread state of the workspace's latest settled session. The session on screen stays read until the user leaves it and returns, as Paseo ends the view before marking.
func (s *AppState) MarkWorkspaceUnread(workspaceID string) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if _, err := cl.MarkWorkspaceUnread(ctx, workspaceID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// NotificationPreferences returns this install's notification preferences (defaults filled in).
func (s *AppState) NotificationPreferences() protocol.NotificationPreferences {
	return protocol.ParseNotificationPreferences([]byte(s.NotificationPrefsPref.Get()))
}

// SetNotificationPreferences persists this install's notification preferences.
func (s *AppState) SetNotificationPreferences(p protocol.NotificationPreferences) {
	if b, err := marshalJSON(p); err == nil {
		_ = s.NotificationPrefsPref.Set(string(b))
	}
}

// handleSessionAttention shows the OS notification the daemon picked this client for, when the user's preferences take it.
func (s *AppState) handleSessionAttention(ev protocol.SessionAttentionEvent) {
	s.handleSessionAttentionOn("", ev)
}

// isActiveBackgroundHost reports whether hostID refers to the active host (by saved host ID or by matching ServerID), so background attention events for the active daemon are never delivered twice.
func (s *AppState) isActiveBackgroundHost(hostID string) bool {
	if hostID == "" {
		return false
	}
	if hostID == s.ActiveHostID.GetUntracked() {
		return true
	}
	if srv := s.ServerInfo.GetUntracked().ServerID; srv != "" && s.RemoteSessions.GetUntracked()[hostID].ServerID == srv {
		return true
	}
	return false
}

func (s *AppState) handleSessionAttentionOn(hostID string, ev protocol.SessionAttentionEvent) {
	s.Refresh.heard(ev)
	if !ev.ShouldNotify {
		return
	}
	if s.isActiveBackgroundHost(hostID) {
		return
	}
	if !s.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "session", Reason: ev.Reason, Muted: ev.Muted}) {
		return
	}
	sessions := s.Sessions.GetUntracked()
	workspaces := s.Workspaces.GetUntracked()
	hostName := ""
	if hostID != "" {
		if h, ok := s.RemoteSessions.GetUntracked()[hostID]; ok {
			sessions = h.Sessions
			workspaces = h.Workspaces
			hostName = strings.TrimSpace(h.Name)
		}
	}
	sessionTitle, question := "", false
	for i := range sessions {
		if a := &sessions[i]; a.ID == ev.SessionID {
			sessionTitle, question = a.Title, protocol.SessionAsksQuestion(*a)
			break
		}
	}
	if ev.Reason == protocol.AttentionBack {
		// The workspace was snoozed, not the session.
		for _, w := range workspaces {
			if w.ID == ev.WorkspaceID && strings.TrimSpace(w.Title) != "" {
				sessionTitle = w.Title
				break
			}
		}
	}
	workspaceTitle := ""
	if ev.Reason == protocol.AttentionFinished {
		// The body of a finish is the workspace status or the reply's first sentence the daemon chose.
		for _, w := range workspaces {
			if w.ID == ev.WorkspaceID {
				workspaceTitle = w.Title
				break
			}
		}
	}
	title := s.attentionTitle(ev.Reason, question, sessionTitle, workspaceTitle)
	if hostName != "" {
		title = hostName + " · " + title
	}
	n := core.Notification{
		ID:    protocol.SessionNotificationID(ev.SessionID),
		Title: title,
		Body:  ev.Notification.Body,
	}
	s.offerPermissionActionsOn(hostID, ev, &n)
	s.offerReplyOn(hostID, ev, &n)
	if ev.Reason == protocol.AttentionFinished {
		s.notifyFinished(n)
		return
	}
	s.notifyNow(n)
}

// attentionTitle is the title of the notification about a session that waits for reason, where question tells an answer it waits for from a permission. A finish names where it happened, "<workspace> · <session>".
func (s *AppState) attentionTitle(reason string, question bool, sessionTitle, workspaceTitle string) string {
	if reason == protocol.AttentionFinished && strings.TrimSpace(workspaceTitle) != "" {
		return protocol.WorkspaceSessionTitle(workspaceTitle, sessionTitle)
	}
	cx := s.Scope
	var title string
	switch reason {
	case protocol.AttentionPermission:
		title = locales.NotifyTitleSessionPermission(cx)
		if question {
			title = locales.NotifyTitleSessionQuestion(cx)
		}
	case protocol.AttentionError:
		title = locales.NotifyTitleSessionError(cx)
	case protocol.AttentionBack:
		title = locales.NotifyTitleSnoozeOver(cx)
	default:
		title = locales.NotifyTitleSessionFinished(cx)
	}
	if strings.TrimSpace(sessionTitle) != "" {
		title += " · " + sessionTitle
	}
	return title
}

// waitsForUserSince is since when session a waits for the user, zero when it does not or its computer does not say. A request carries its own time, as AttentionTimestamp is only set for what ended.
func waitsForUserSince(a *protocol.SessionSnapshot) time.Time {
	if !a.AttentionRequired || a.Archived {
		return time.Time{}
	}
	if since := protocol.SessionNeedsInputSince(*a); since != nil {
		return *since
	}
	if a.AttentionTimestamp != nil {
		return *a.AttentionTimestamp
	}
	return time.Time{}
}

// newAttention is the title of the notification for session a, whose computer sent no event for it, and whether one is due: a waits for the user since a later time than known, and the notification settings take it.
func (s *AppState) newAttention(a *protocol.SessionSnapshot, workspaces []protocol.Workspace, known time.Time) (title string, due bool) {
	if !waitsForUserSince(a).After(known) {
		return "", false
	}
	now := s.Scope.WallTime()
	var ws protocol.Workspace
	if at := slices.IndexFunc(workspaces, func(w protocol.Workspace) bool { return w.ID == a.WorkspaceID }); at >= 0 {
		ws = workspaces[at]
	}
	// The reason of a request names its tool, which the settings and the title do not know.
	reason := cmp.Or(protocol.AttentionKind(a.AttentionReason), a.AttentionReason)
	kind := protocol.NotificationKind{Kind: "session", Reason: reason, Muted: a.IsMuted(now) || ws.IsMuted(now)}
	if ws.IsSnoozed(now) || kind.Muted && !kind.NotificationUrgent() || !s.NotificationPreferences().ShouldDeliver(kind) {
		return "", false
	}
	return s.attentionTitle(reason, protocol.SessionAsksQuestion(*a), a.Title, ws.Title), true
}

// linkedTitle puts the name of the computer before the title of a notification about another one than the active host.
func linkedTitle(host, title string) string {
	if host = strings.TrimSpace(host); host == "" {
		return title
	}
	return host + " · " + title
}

// tellOfLinkedHost shows a notification for each session that began to wait for the user on a computer the app only lists through its daemon, since the list was as in was. No event comes from there, as that computer knows nothing of this app. The notification names what waits and nothing of the request, which is read in the app. The first list of a computer is no news, and a phone has means of its own (BackgroundRefreshState).
func (s *AppState) tellOfLinkedHost(was RemoteHost, sessions []protocol.SessionSnapshot, workspaces []protocol.Workspace) {
	if was.Fetched.IsZero() || s.isActiveBackgroundHost(was.ID) || core.Untracked(s.Scope, s.Scope.Env().Idiom) != core.IdiomDesktop {
		return
	}
	known := make(map[string]time.Time, len(was.Sessions))
	for i := range was.Sessions {
		known[was.Sessions[i].ID] = waitsForUserSince(&was.Sessions[i])
	}
	for i := range sessions {
		a := &sessions[i]
		title, due := s.newAttention(a, workspaces, known[a.ID])
		if !due {
			continue
		}
		n := core.Notification{ID: protocol.SessionNotificationID(a.ID), Title: linkedTitle(was.Name, title)}
		if a.AttentionReason == protocol.AttentionFinished {
			s.notifyFinished(n)
		} else {
			s.notifyNow(n)
		}
	}
}

// handleTerminalAttention shows a terminal's needs-input or finished notification when the daemon picked this client.
func (s *AppState) handleTerminalAttention(ev protocol.TerminalAttentionEvent) {
	s.handleTerminalAttentionOn("", ev)
}

func (s *AppState) handleTerminalAttentionOn(hostID string, ev protocol.TerminalAttentionEvent) {
	if !ev.ShouldNotify {
		return
	}
	if s.isActiveBackgroundHost(hostID) {
		return
	}
	if !s.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "terminal", Reason: ev.Reason, Muted: ev.Muted}) {
		return
	}
	cx := s.Scope
	title := locales.NotifyTitleTerminalFinished(cx)
	if ev.Reason == protocol.TerminalAttentionNeedsInput {
		title = locales.NotifyTitleTerminalNeedsInput(cx)
	}
	if hostID != "" {
		if h, ok := s.RemoteSessions.GetUntracked()[hostID]; ok && strings.TrimSpace(h.Name) != "" {
			title = strings.TrimSpace(h.Name) + " · " + title
		}
	}
	n := core.Notification{
		ID:    protocol.TerminalNotificationID(ev.WorkspaceID, ev.TerminalID),
		Title: title,
		Body:  ev.Body,
	}
	if ev.Reason != protocol.TerminalAttentionNeedsInput {
		s.notifyFinished(n)
		return
	}
	s.notifyNow(n)
}

// OpenNotificationTarget routes Studio notices, session IDs, terminal links and automations to their destination, and runs opened once the session or the terminal shows, which may take until the host has listed it.
func (s *AppState) OpenNotificationTarget(id string, opened func()) {
	switch {
	case id == gatheredNotificationID:
		s.ActiveNav.Set(NavHome)
		opened()
	case strings.HasPrefix(id, "studio:"):
		if pages := s.Shell.Pages; pages != nil {
			pages.OpenStudioOrders()
		} else {
			s.OpenMission(strings.TrimPrefix(id, "studio:"))
		}
	case strings.HasPrefix(id, "session:"):
		s.openPressed(&pressedTarget{session: strings.TrimPrefix(id, "session:"), opened: opened})
	case strings.HasPrefix(id, "terminal:"):
		wsID, termID, ok := strings.Cut(strings.TrimPrefix(id, "terminal:"), ":")
		if !ok || termID == "" {
			return
		}
		if wsID == "" {
			for _, t := range s.Terminals.GetUntracked() {
				if t.ID == termID {
					wsID = t.WorkspaceID
					break
				}
			}
		}
		if wsID == "" {
			return
		}
		s.openPressed(&pressedTarget{workspace: wsID, terminal: termID, opened: opened})
	case strings.HasPrefix(id, "automation:"):
		s.openAutomationNotice(id, opened)
	}
}

// OpenSession selects the session's workspace, the session and the chat pane. When the session lives on a remote host, it switches to that host first.
func (s *AppState) OpenSession(sessionID string) bool {
	list := s.Sessions.GetUntracked()
	if idx := s.sessionIdx.findSession(list, sessionID); idx >= 0 {
		a := list[idx]
		s.leaveTerminal()
		s.SelectWorkspace(a.WorkspaceID)
		s.SelectSession(a.ID)
		s.ActivePane.Set(PaneChat)
		s.RecordUserActivity()
		return true
	}
	if h, ok := s.remoteHostOf(sessionID); ok {
		for _, a := range h.Sessions {
			if a.ID == sessionID {
				s.openOnRemoteHost(h.ID, a.WorkspaceID, func(string) { s.OpenSession(sessionID) })
				return true
			}
		}
	}
	return false
}

// OpenAttention is where every "go handle it" entry lands (sidebar row, workspace.navigate.next_attention, Bots): the workspace's session that waits on the user, on its chat, with the attention slot asked to take focus. A workspace with nothing pending opens as SelectWorkspace restores it. It reports whether it landed on a session.
func (s *AppState) OpenAttention(wsID string) bool {
	if id := attentionSession(s.Sessions.GetUntracked(), wsID); id != "" && s.OpenSession(id) {
		s.Shell.FocusAttentionSlot.Set(true)
		return true
	}
	s.SelectWorkspace(wsID)
	return false
}

// attentionSession picks the session OpenAttention opens in workspace wsID, "" when none waits on the user: the top-level session through which the workspace's most urgent wait goes (WorkspaceAttention's ranking, the most recently active on a tie), whatever the workspace's snooze.
func attentionSession(sessions []protocol.SessionSnapshot, wsID string) string {
	kind, top, _, _ := sessionsAttention(sessions, wsID)
	if !kind.NeedsUser() {
		return ""
	}
	return top.ID
}

// NotificationLinkTarget turns a kaji://session/<id> or kaji://terminal/<workspace>/<id> link (paseo:// too) into an OpenNotificationTarget ID, or "".
func NotificationLinkTarget(link string) string {
	rest, ok := strings.CutPrefix(link, "kaji://")
	if !ok {
		rest, ok = strings.CutPrefix(link, "paseo://")
	}
	if !ok {
		return ""
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "session" && parts[1] != "":
		return "session:" + parts[1]
	case len(parts) == 3 && parts[0] == "terminal" && parts[2] != "":
		return "terminal:" + parts[1] + ":" + parts[2]
	}
	return ""
}
