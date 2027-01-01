package state

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// lastConversationKey names a workspace of one computer.
type lastConversationKey struct{ host, workspace string }

// LastConversation is the newest conversation of a workspace that has none in the lists, as all of them are archived, and nil for one that never had any. known is false until ReadLastConversation has an answer (tracked).
func (s *AppState) LastConversation(workspaceID string) (last *protocol.SessionSnapshot, known bool) {
	last, known = s.lastConversations.Get()[lastConversationKey{s.ActiveHostID.Get(), workspaceID}]
	return last, known
}

// ReadLastConversation asks the computer for what LastConversation tells. The lists leave archived conversations out, as there are many more of them than of the others.
func (s *AppState) ReadLastConversation(workspaceID string) {
	cl, key := s.Client(), lastConversationKey{s.ActiveHostID.GetUntracked(), workspaceID}
	if cl == nil || workspaceID == "" || s.readingConversations[key] {
		return
	}
	s.readingConversations[key] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		list, err := cl.ListSessions(ctx, workspaceID, true)
		s.Scope.Post(func() {
			delete(s.readingConversations, key)
			// Nobody asked for it, so a failure stays silent. The next connection tries again.
			if err != nil || s.Client() != cl {
				return
			}
			next := maps.Clone(s.lastConversations.GetUntracked())
			next[key] = newestConversation(list)
			s.lastConversations.Set(next)
		})
	}()
}

// newestConversation is the one changed last, without side chats and the sessions that another one started.
func newestConversation(list []protocol.SessionSnapshot) *protocol.SessionSnapshot {
	var last *protocol.SessionSnapshot
	for i := range list {
		if a := &list[i]; a.ParentSessionID == "" && a.SideChatOf == "" && (last == nil || a.UpdatedAt.After(last.UpdatedAt)) {
			last = a
		}
	}
	return last
}

// OpenConversation shows a conversation of a workspace, also an archived one, which no list has. It can be read as it is and restored from there.
func (s *AppState) OpenConversation(workspaceID, sessionID string) {
	if s.OpenSession(sessionID) {
		return
	}
	s.leaveTerminal()
	s.SelectWorkspace(workspaceID)
	s.SelectSession(sessionID)
	s.ActivePane.Set(PaneChat)
	s.RecordUserActivity()
	s.readSession(sessionID)
}

// openCard opens a workspace by a key, as a press on its card does: on the session that waits for the user, or on the conversation that the card shows. A list without cards opens what the workspace had on screen last.
func (s *AppState) openCard(workspaceID string) {
	w := s.workspaceByID(workspaceID)
	if s.OpenAttention(workspaceID) || w == nil || w.Archived || !s.Workbench() || strings.TrimSpace(s.SidebarFilter.GetUntracked()) != "" {
		return
	}
	id := core.Untracked(s.Scope, func() string { return s.WorkspaceSessionID(workspaceID) })
	if id == "" {
		if last := s.lastConversations.GetUntracked()[lastConversationKey{s.ActiveHostID.GetUntracked(), workspaceID}]; last != nil {
			id = last.ID
		}
	}
	if id != "" {
		s.OpenConversation(workspaceID, id)
	}
}
