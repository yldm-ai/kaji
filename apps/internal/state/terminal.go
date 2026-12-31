package state

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TerminalProfiles returns the daemon's terminal profiles.
func (s *AppState) TerminalProfiles() []protocol.TerminalProfile {
	return s.DaemonConfig.Get().TerminalProfiles
}

// RenameTerminal sets a terminal's title on the daemon.
func (s *AppState) RenameTerminal(id, title string) {
	cl := s.askedClient()
	title = strings.TrimSpace(title)
	if cl == nil || id == "" || title == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		info, err := cl.RenameTerminal(ctx, id, title)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertTerminal(info)
		})
	}()
}

// A workspace refresh can finish after an attach, rename or explicit stop. Older lists cannot override those changes.
func (s *AppState) applyTerminalList(revision uint64, terms []protocol.TerminalInfo) {
	if revision != s.terminalRevision {
		return
	}
	s.Terminals.Set(terms)
}

// activateTerminal makes a terminal the user started or chose the active one, unless they went to another workspace meanwhile.
func (s *AppState) activateTerminal(info protocol.TerminalInfo) {
	if info.WorkspaceID != "" && info.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
		return
	}
	s.upsertTerminal(info)
	s.ActiveTerminalID.Set(info.ID)
	s.FocusTerminal(info.ID)
}

// terminalEnded takes a terminal that ended out of the list once the daemon no longer has it. One whose program exited stays with its last output until it is closed.
func (s *AppState) terminalEnded(ti protocol.TerminalInfo) {
	cl := s.Client()
	if cl == nil || (ti.WorkspaceID != "" && ti.WorkspaceID != s.SelectedWorkspaceID.GetUntracked()) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		terms, err := cl.ListTerminals(ctx, ti.WorkspaceID)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			if slices.ContainsFunc(terms, func(t protocol.TerminalInfo) bool { return t.ID == ti.ID }) {
				s.upsertTerminal(ti)
				return
			}
			s.dropTerminal(ti.ID)
		})
	}()
}

// dropTerminal forgets a terminal the daemon no longer has.
func (s *AppState) dropTerminal(id string) {
	next := slices.DeleteFunc(slices.Clone(s.Terminals.GetUntracked()), func(t protocol.TerminalInfo) bool { return t.ID == id })
	s.terminalRevision++
	s.Terminals.Set(next)
	// A desk goes to the pane beside the closed one.
	if s.TerminalDesk.GetUntracked() != nil || s.ActiveTerminalID.GetUntracked() != id {
		return
	}
	if len(next) > 0 {
		s.ActiveTerminalID.Set(next[0].ID)
	} else {
		s.ActiveTerminalID.Set("")
	}
}

// FocusTerminal tells the daemon the user looks at a terminal, clearing its finished or needs-input attention.
func (s *AppState) FocusTerminal(id string) {
	cl := s.Client()
	if cl == nil || id == "" {
		return
	}
	wants := func(t protocol.TerminalInfo) bool {
		return t.ID == id && t.Activity != nil && t.Activity.AttentionReason != ""
	}
	// Those of a workspace that is only being opened are not read yet, but the ones that wait are known for all of them.
	if !slices.ContainsFunc(s.Terminals.GetUntracked(), wants) && !slices.ContainsFunc(s.waitingTerminals.GetUntracked(), wants) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = cl.FocusTerminal(ctx, id)
	}()
}

// terminalVisible reports whether the user is looking at terminal id now, which a phone never shows.
func (s *AppState) terminalVisible(workspaceID, id string) bool {
	if s.SinglePane.GetUntracked() || s.ActiveNav.GetUntracked() != NavWorkspace || s.SelectedWorkspaceID.GetUntracked() != workspaceID {
		return false
	}
	pane := s.ActivePane.GetUntracked() == PaneTerminal || s.SplitPane.GetUntracked() == PaneTerminal || core.Untracked(s.Scope, s.workbenchDock)
	if d := s.TerminalDesk.GetUntracked(); d != nil {
		return pane && d.showing(id)
	}
	return pane && s.ActiveTerminalID.GetUntracked() == id
}

// onTerminalAttention shows a toast when a terminal the user is not looking at finishes or waits for input, and clears the attention of one they are.
func (s *AppState) onTerminalAttention(ev protocol.TerminalAttentionEvent) {
	s.onTerminalAttentionOn("", ev)
}

func (s *AppState) onTerminalAttentionOn(hostID string, ev protocol.TerminalAttentionEvent) {
	if hostID == "" {
		if s.terminalVisible(ev.WorkspaceID, ev.TerminalID) {
			s.FocusTerminal(ev.TerminalID)
			return
		}
	} else if s.isActiveBackgroundHost(hostID) {
		return
	}
	title := locales.TerminalAttentionFinished(s.Scope)
	if ev.Reason == protocol.TerminalAttentionNeedsInput {
		title = locales.TerminalAttentionNeedsInput(s.Scope)
	}
	body := ev.Body
	if hostID == "" {
		if ws := s.workspaceByID(ev.WorkspaceID); ws != nil {
			body = ws.Title + " · " + body
		} else if ev.Cwd != "" {
			body = filepath.Base(ev.Cwd) + " · " + body
		}
		s.Toasts.Show(ui.ToastContent{
			Title:       title,
			Description: body,
			OnPress:     func() { s.OpenTerminal(ev.WorkspaceID, ev.TerminalID) },
		})
		return
	}
	if h, ok := s.RemoteSessions.GetUntracked()[hostID]; ok {
		if name := strings.TrimSpace(h.Name); name != "" {
			title = name + " · " + title
		}
		wsTitle := ""
		for _, w := range h.Workspaces {
			if w.ID == ev.WorkspaceID {
				wsTitle = w.Title
				break
			}
		}
		if wsTitle != "" {
			body = wsTitle + " · " + body
		} else if ev.Cwd != "" {
			body = filepath.Base(ev.Cwd) + " · " + body
		}
	} else if ev.Cwd != "" {
		body = filepath.Base(ev.Cwd) + " · " + body
	}
	s.Toasts.Show(ui.ToastContent{
		Title:       title,
		Description: body,
		OnPress: func() {
			s.openOnRemoteHost(hostID, ev.WorkspaceID, func(wsID string) { s.OpenTerminal(wsID, ev.TerminalID) })
		},
	})
}

func (s *AppState) workspaceByID(id string) *protocol.Workspace {
	list := s.Workspaces.GetUntracked()
	if idx := s.wsIdx.findWorkspace(list, id); idx >= 0 {
		cp := list[idx]
		return &cp
	}
	return nil
}

// OpenTerminal shows a workspace's terminal in the Terminal pane.
func (s *AppState) OpenTerminal(workspaceID, id string) {
	if workspaceID != "" && s.SelectedWorkspaceID.GetUntracked() != workspaceID {
		s.SelectWorkspace(workspaceID)
	}
	s.ActiveNav.Set(NavWorkspace)
	if s.ActivePane.GetUntracked() != PaneTerminal && s.SplitPane.GetUntracked() != PaneTerminal {
		s.ShowPane(PaneTerminal)
	}
	s.ActiveTerminalID.Set(id)
	s.FocusTerminal(id)
	s.revealTool()
}

// pendingTerminalLaunchTTL bounds how long a terminal launch waits for the terminal pane of its workspace once that exists, so a pane that never opened does not launch it in a later workspace.
const pendingTerminalLaunchTTL = time.Minute

type pendingTerminalLaunch struct {
	profileID string
	// key is the creation the launch belongs to, and at when its workspace was created, zero until then.
	key string
	at  time.Time
}

// CreateWorkspaceWithTerminal creates a workspace whose launch target is a terminal from profileID ("" for the default shell) instead of a chat session (Paseo's new-workspace LaunchTarget). onCreated is that of CreateWorkspaceInPane.
func (s *AppState) CreateWorkspaceWithTerminal(req protocol.CreateWorkspaceRequest, profileID string, onCreated func() bool) {
	req.InitialSession = nil
	req.InitialPrompt = ""
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		req.IdempotencyKey = newIdempotencyKey(protocol.CreationKindWorkspace)
	}
	s.mu.Lock()
	s.pendingTermLaunch = &pendingTerminalLaunch{profileID: profileID, key: req.IdempotencyKey}
	s.mu.Unlock()
	s.CreateWorkspaceInPane(req, "", onCreated)
}

// readyTerminalLaunch lets the terminal launch of the creation keyed by key start now that its workspace exists; it reports false when the creation has none.
func (s *AppState) readyTerminalLaunch(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingTermLaunch == nil || s.pendingTermLaunch.key != key {
		return false
	}
	s.pendingTermLaunch.at = time.Now()
	return true
}

// TakeTerminalLaunchProfile returns and clears the profile a new workspace's first terminal launches from; ok is false when none is pending.
func (s *AppState) TakeTerminalLaunchProfile() (profileID string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pendingTermLaunch
	if p == nil || p.at.IsZero() {
		return "", false
	}
	s.pendingTermLaunch = nil
	if time.Since(p.at) > pendingTerminalLaunchTTL {
		return "", false
	}
	return p.profileID, true
}

// dropPendingTerminalLaunch forgets the terminal launch of the creation keyed by key, which failed.
func (s *AppState) dropPendingTerminalLaunch(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingTermLaunch != nil && s.pendingTermLaunch.key == key {
		s.pendingTermLaunch = nil
	}
}
