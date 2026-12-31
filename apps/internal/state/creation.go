package state

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newIdempotencyKey names one user-initiated creation, so a resend after a dropped connection replays it instead of creating twice.
func newIdempotencyKey(kind protocol.CreationKind) string {
	return string(kind) + "-" + uuid.NewString()
}

// NewCardKey names the request for a new board card, for BoardCard.Key: a form or a plan that is saved again after an error sends the same one.
func NewCardKey() string { return "card-" + uuid.NewString() }

// newClientMessageID names one composer send; the daemon uses it as the user row ID and delivers it once.
func newClientMessageID() string {
	return "cm-" + uuid.NewString()
}

// creationTimeout is how long a workspace creation is waited for. Giving up any earlier would report a failure for a creation that still succeeds.
const creationTimeout = protocol.WorktreeTimeout

// reconnectTimeout is how long a request waits for the host to come back after the connection dropped.
const reconnectTimeout = 2 * time.Minute

// callAcrossReconnect runs fn on the daemon client and, when the socket drops before the reply, waits for the reconnect and resends until window elapses or the host stays away for reconnectTimeout. fn must be idempotent (an idempotencyKey or clientMessageId request).
func (s *AppState) callAcrossReconnect(window time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	s.mu.Lock()
	host := s.clientHostID
	s.mu.Unlock()
	return s.callOnHost(host, window, fn)
}

func (s *AppState) callOnHost(host string, window time.Duration, fn func(context.Context, *client.Client) error) error {
	deadline := time.Now().Add(window)
	cl := s.WaitClient(5 * time.Second)
	if cl == nil {
		return errNotConnected
	}
	for {
		s.mu.Lock()
		match := s.client == cl && s.clientHostID == host
		s.mu.Unlock()
		if !match {
			return errNotConnected
		}
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		err := fn(ctx, cl)
		cancel()
		if err == nil || !errors.Is(err, client.ErrConnectionLost) {
			return err
		}
		next := s.waitReplacementClient(cl, min(time.Until(deadline), reconnectTimeout))
		if next == nil {
			return err
		}
		cl = next
	}
}

// requestWorkspace has the daemon create the workspace of req, which carries an idempotency key, and waits for it.
func (s *AppState) requestWorkspace(req protocol.CreateWorkspaceRequest) (resp protocol.CreateWorkspaceResponse, err error) {
	err = s.callAcrossReconnect(creationTimeout, func(ctx context.Context, cl *client.Client) error {
		var err error
		if req.BotID != "" && !cl.ServerInfo().Features.BotSessions {
			return errors.New("host does not support bot sessions")
		}
		resp, err = cl.CreateWorkspace(ctx, req)
		return err
	})
	return resp, err
}

// waitReplacementClient waits for a connected client other than stale.
func (s *AppState) waitReplacementClient(stale *client.Client, timeout time.Duration) *client.Client {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cl := s.Client(); cl != nil && cl != stale {
			return cl
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// applyCreationUpdate advances the in-flight workspace creation shown by the New Workspace dialog; stale revisions and other keys are ignored.
func (s *AppState) applyCreationUpdate(snap protocol.CreationSnapshot) {
	if s.Home != nil {
		s.Home.progress(snap)
	}
	cur := s.WorkspaceCreation.GetUntracked()
	if snap.Kind != protocol.CreationKindWorkspace || cur == nil || cur.IdempotencyKey != snap.IdempotencyKey || snap.Revision < cur.Revision {
		return
	}
	s.WorkspaceCreation.Set(&snap)
}

// UserPlace is where the user is: the computer, the page and, in a workspace, its conversation, or among the bots the one that is open.
type UserPlace struct {
	host               string
	nav                NavSection
	workspace, session string
	bot, group         string
}

// Place is where the user is now, for something that is ready only later.
func (s *AppState) Place() UserPlace {
	return UserPlace{
		host: s.ActiveHostID.GetUntracked(), nav: s.ActiveNav.GetUntracked(), workspace: s.SelectedWorkspaceID.GetUntracked(), session: s.SelectedSessionID.GetUntracked(),
		bot: s.Bots.SelectedBotID.GetUntracked(), group: s.Bots.SelectedGroupID.GetUntracked(),
	}
}

// On reports whether the user is still on the computer of p, whose lists the app has.
func (p UserPlace) On(s *AppState) bool { return s.ActiveHostID.GetUntracked() == p.host }

// leaves reports whether the user went from place from to p. A conversation that shows where there was none came by itself.
func (p UserPlace) leaves(from UserPlace) bool {
	return p.host != from.host || p.nav != from.nav || p.workspace != from.workspace || from.session != "" && p.session != "" && p.session != from.session || p.bot != from.bot || p.group != from.group
}

// Arrive goes to something called name that the user asked for at from and that is there now. When they went elsewhere meanwhile, a notice offers it instead: show opens it on the computer of from, and away, which may be nil, from another one.
func (s *AppState) Arrive(from UserPlace, name string, show, away func()) {
	if !s.Place().leaves(from) {
		show()
		return
	}
	s.offer(from, name, show, away)
}

// offer is the notice of Arrive.
func (s *AppState) offer(from UserPlace, name string, show, away func()) {
	content := ui.ToastContent{Type: ui.ToastSuccess, Title: locales.ShellFolderCreated(s.Scope, name)}
	if from.On(s) || away != nil {
		content.Action = locales.ShellOpen(s.Scope)
		content.OnAction = func() {
			if from.On(s) {
				show()
			} else if away != nil {
				away()
			}
		}
	}
	s.Toasts.Show(content)
}

// finishWorkspaceCreation clears the in-flight creation if it is still the one keyed by key.
func (s *AppState) finishWorkspaceCreation(key string) {
	if cur := s.WorkspaceCreation.GetUntracked(); cur != nil && cur.IdempotencyKey == key {
		s.WorkspaceCreation.Set(nil)
	}
}

// CreatingWorkspace reports whether a New Workspace creation is in flight.
func (s *AppState) CreatingWorkspace() bool {
	return s.WorkspaceCreation.Get() != nil
}
