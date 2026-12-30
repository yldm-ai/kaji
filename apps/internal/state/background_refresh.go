package state

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// refreshEvery is the shortest wait between two looks at the computers. The system decides how much longer it takes.
	refreshEvery = core.MinBackgroundRefreshInterval
	// refreshDeadline bounds one look. The system gives an app about 30 seconds and grants less to one that uses them up.
	refreshDeadline = 15 * time.Second
	// refreshAsk is how long a computer may take for one answer. Its connection may have died while the app was suspended, and the next try goes over the new one.
	refreshAsk = 4 * time.Second
)

// BackgroundRefreshState has the phone look at its computers from time to time while the app is out of sight, and tell what waits for the user there. It works while the system keeps the app in memory: one that the system started anew for it has no window and does nothing.
type BackgroundRefreshState struct {
	app       *AppState
	on        *core.Persisted[bool]
	supported bool
	// told is when the user was last told about a session, on the UI goroutine.
	told map[string]time.Time
}

// refreshWindow is the app a background refresh reaches; the handler is set before there is a window.
var refreshWindow atomic.Pointer[BackgroundRefreshState]

func newBackgroundRefreshState(cx *core.Scope, s *AppState) *BackgroundRefreshState {
	idiom := cx.Env().Idiom()
	r := &BackgroundRefreshState{
		app:       s,
		on:        core.NewPersisted(cx, "kaji.backgroundRefresh", true, core.PersistOptions{}),
		supported: (idiom == core.IdiomPhone || idiom == core.IdiomTablet) && cx.Env().CanBackgroundRefresh(),
		told:      map[string]time.Time{},
	}
	if !r.supported {
		return r
	}
	refreshWindow.Store(r)
	cx.Cleanup(func() { refreshWindow.CompareAndSwap(r, nil) })
	wanted := core.NewMemo(cx, func() bool { return r.on.Get() && s.NotificationPreferences().Enabled })
	cx.Effect(func() {
		if wanted.Get() {
			_ = core.ScheduleBackgroundRefresh(refreshEvery)
		} else {
			_ = core.CancelBackgroundRefresh()
		}
	})
	return r
}

// Supported reports whether the system lets this app look at its computers while it is out of sight.
func (r *BackgroundRefreshState) Supported() bool { return r != nil && r.supported }

// On reports whether the user wants it (tracked).
func (r *BackgroundRefreshState) On() bool { return r.Supported() && r.on.Get() }

// SetOn turns it on or off.
func (r *BackgroundRefreshState) SetOn(on bool) error { return r.on.Set(on) }

// heard notes that the computer told of a session itself, to this device or to another one that it chose.
func (r *BackgroundRefreshState) heard(ev protocol.SessionAttentionEvent) {
	if r.Supported() {
		r.told[ev.SessionID] = ev.Timestamp
	}
}

// RefreshInBackground looks at the computers once; main gives it to core.OnBackgroundRefresh. Without a window the credentials of the computers are out of reach while the phone is locked, so it ends without having touched anything.
func RefreshInBackground(run *core.BackgroundRefresh) error {
	if r := refreshWindow.Load(); r != nil {
		ctx, cancel := context.WithTimeout(run.Context(), refreshDeadline)
		defer cancel()
		r.look(ctx)
	}
	return nil
}

// onUI runs fn on the UI goroutine and waits for it, false when ctx ends first.
func (r *BackgroundRefreshState) onUI(ctx context.Context, fn func()) bool {
	done := make(chan struct{})
	r.app.Scope.Post(func() {
		defer close(done)
		if ctx.Err() == nil {
			fn()
		}
	})
	select {
	case <-done:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// look renews the connections, asks every computer for its sessions and tells what began to wait since the app last heard of it.
func (r *BackgroundRefreshState) look(ctx context.Context) {
	s := r.app
	allowed := make(chan bool, 1)
	if !r.onUI(ctx, func() {
		if !r.on.GetUntracked() || !s.NotificationPreferences().Enabled || core.Untracked(s.Scope, s.Scope.Env().Lifecycle) != core.LifecycleBackground {
			allowed <- false
			return
		}
		s.Scope.NotificationPermission(func(p core.NotificationPermission) { allowed <- p == core.NotificationsGranted })
	}) {
		return
	}
	select {
	case ok := <-allowed:
		if !ok {
			return
		}
	case <-ctx.Done():
		return
	}
	var hosts []string
	known := map[string]time.Time{}
	if !r.onUI(ctx, func() {
		note := func(list []protocol.SessionSnapshot) {
			for i := range list {
				if at := list[i].AttentionTimestamp; list[i].AttentionRequired && at != nil {
					known[list[i].ID] = *at
				}
			}
		}
		note(s.Sessions.GetUntracked())
		for _, h := range s.RemoteSessions.GetUntracked() {
			note(h.Sessions)
		}
		active := s.ActiveHostID.GetUntracked()
		for _, h := range s.Hosts.GetUntracked() {
			if h.ID == active || h.listedInBackground() {
				hosts = append(hosts, h.ID)
			}
		}
		s.checkConnections(false)
	}) {
		return
	}
	var wg sync.WaitGroup
	for _, id := range hosts {
		wg.Go(func() {
			sessions, workspaces, ok := r.ask(ctx, id)
			if !ok {
				return
			}
			var shown sync.WaitGroup
			if !r.onUI(ctx, func() { r.tell(sessions, workspaces, known, &shown) }) {
				return
			}
			answered := make(chan struct{})
			go func() {
				shown.Wait()
				close(answered)
			}()
			select {
			case <-answered:
			case <-ctx.Done():
				return
			}
			r.awaitLists(ctx, id, sessions)
		})
	}
	wg.Wait()
}

// ask reads the sessions and workspaces of computer id, over whichever connection to it answers before ctx ends.
func (r *BackgroundRefreshState) ask(ctx context.Context, id string) (sessions []protocol.SessionSnapshot, workspaces []protocol.Workspace, ok bool) {
	for ; ctx.Err() == nil; r.pause(ctx) {
		cl := r.app.hostClient(id)
		if cl == nil {
			continue
		}
		actx, cancel := context.WithTimeout(ctx, refreshAsk)
		sessions, err := cl.ListSessions(actx, "", false)
		if err == nil {
			workspaces, err = cl.ListWorkspaces(actx, false)
		}
		cancel()
		if err == nil {
			return sessions, workspaces, true
		}
	}
	return nil, nil, false
}

func (r *BackgroundRefreshState) pause(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(200 * time.Millisecond):
	}
}

// tell shows a notification for each of sessions that waits for the user since a later time than known says, as the notification settings take it. It names what a notification of the computer names in its title and nothing of the request: that is read in the app.
func (r *BackgroundRefreshState) tell(sessions []protocol.SessionSnapshot, workspaces []protocol.Workspace, known map[string]time.Time, shown *sync.WaitGroup) {
	s, now := r.app, r.app.Scope.WallTime()
	for i := range sessions {
		a := &sessions[i]
		if !a.AttentionRequired || a.Archived || a.AttentionTimestamp == nil || !a.AttentionTimestamp.After(known[a.ID]) || !a.AttentionTimestamp.After(r.told[a.ID]) {
			continue
		}
		var ws protocol.Workspace
		if at := slices.IndexFunc(workspaces, func(w protocol.Workspace) bool { return w.ID == a.WorkspaceID }); at >= 0 {
			ws = workspaces[at]
		}
		kind := protocol.NotificationKind{Kind: "session", Reason: a.AttentionReason, Muted: a.IsMuted(now) || ws.IsMuted(now)}
		if ws.IsSnoozed(now) || kind.Muted && !kind.NotificationUrgent() || !s.NotificationPreferences().ShouldDeliver(kind) {
			continue
		}
		r.told[a.ID] = *a.AttentionTimestamp
		n := core.Notification{ID: protocol.SessionNotificationID(a.ID), Title: s.attentionTitle(a.AttentionReason, a.Title, ws.Title)}
		if a.AttentionReason == protocol.AttentionFinished && s.NotifyFinishedEvery.GetUntracked() > 0 {
			s.notifyFinished(n)
			continue
		}
		s.dropGathered(n.ID)
		shown.Add(1)
		s.showNotification(n, func(bool) { shown.Done() })
	}
}

// awaitLists waits until the app lists what waits in sessions, which the widget and the badge follow, as the system suspends the app once the look is over.
func (r *BackgroundRefreshState) awaitLists(ctx context.Context, id string, sessions []protocol.SessionSnapshot) {
	s := r.app
	ctx, cancel := context.WithTimeout(ctx, liveSettleWait)
	defer cancel()
	for listed := false; !listed && ctx.Err() == nil; r.pause(ctx) {
		if !r.onUI(ctx, func() {
			list := s.RemoteSessions.GetUntracked()[id].Sessions
			if id == s.ActiveHostID.GetUntracked() {
				list = s.Sessions.GetUntracked()
			}
			waits := map[string]bool{}
			for i := range list {
				waits[list[i].ID] = list[i].AttentionRequired
			}
			listed = !slices.ContainsFunc(sessions, func(a protocol.SessionSnapshot) bool { return a.AttentionRequired && !a.Archived && !waits[a.ID] })
		}) {
			return
		}
	}
}
