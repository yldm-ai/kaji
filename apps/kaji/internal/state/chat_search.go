package state

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ChatMatch is a match of the conversation search. HostID and HostName are the remote host's it was found on (RemoteHost), empty for the active one.
type ChatMatch struct {
	protocol.ChatSearchMatch
	HostID, HostName string
}

// chatSearchPause is how long a query has to stay as it is before the other computers are asked, some of them over a slow link.
const chatSearchPause = 300 * time.Millisecond

const chatSearchTimeout = 8 * time.Second

// SearchChats searches the conversations of the active computer and, once the typing pauses, those of every other one. The matches of the active computer come first, then those of the others in the order of RemoteHosts, and the computers that could not be asked are named in ChatSearchUnasked.
func (s *AppState) SearchChats(query string) {
	s.ChatSearchQuery.Set(query)
	s.chatSearch++
	run := s.chatSearch
	q := strings.TrimSpace(query)
	if q == "" {
		s.ChatSearching.Set(false)
		s.ChatSearchResults.Set(nil)
		s.ChatSearchUnasked.Set(nil)
		return
	}
	cl := s.Client()
	var hosts []RemoteHost
	var active string
	s.Scope.Untrack(func() { hosts, active = s.RemoteHosts(), s.ActiveHostName() })
	req := protocol.SearchSessionsRequest{Query: q, Limit: 40}
	// found and unasked are by place: the active computer, then hosts.
	found, unasked := make([][]ChatMatch, len(hosts)+1), make([]string, len(hosts)+1)
	left := len(hosts) + 1
	s.ChatSearching.Set(true)
	answer := func(place int, host RemoteHost, name string, res protocol.SearchSessionsResponse, err error) {
		if s.chatSearch != run {
			return
		}
		left--
		if err != nil {
			unasked[place] = name
		}
		for _, m := range res.Matches {
			match := ChatMatch{ChatSearchMatch: m, HostID: host.ID}
			if host.ID != "" {
				match.HostName = host.Name
			}
			found[place] = append(found[place], match)
		}
		// The rows of the last query stay until this one has some or every computer has answered.
		if all := slices.Concat(found...); len(all) > 0 || left == 0 {
			s.ChatSearchResults.Set(all)
		}
		s.ChatSearchUnasked.Set(slices.DeleteFunc(slices.Clone(unasked), func(name string) bool { return name == "" }))
		s.ChatSearching.Set(left > 0)
	}
	go func() {
		err := errNotConnected
		var res protocol.SearchSessionsResponse
		if cl != nil {
			ctx, cancel := context.WithTimeout(context.Background(), chatSearchTimeout)
			defer cancel()
			res, err = cl.SearchChats(ctx, req)
		}
		s.Scope.Post(func() { answer(0, RemoteHost{}, active, res, err) })
	}()
	if len(hosts) == 0 {
		return
	}
	ask := func() {
		if s.chatSearch != run {
			return
		}
		for i, h := range hosts {
			go func() {
				err := errNotConnected
				var res protocol.SearchSessionsResponse
				if h.Status != RemoteOffline {
					ctx, cancel := context.WithTimeout(context.Background(), chatSearchTimeout)
					defer cancel()
					err = s.callRemoteHost(ctx, h, protocol.MsgSessionSearchReq, req, &res)
				}
				s.Scope.Post(func() { answer(i+1, h, h.Name, res, err) })
			}()
		}
	}
	// The timer must outlive the handler that typed.
	s.Scope.Run(func() { s.Scope.AfterFunc(chatSearchPause, ask) })
}

// OpenChatMatch opens the conversation of a match at the message that matched, on its own computer.
func (s *AppState) OpenChatMatch(m ChatMatch) {
	s.ChatSearchOpen.Set(false)
	open := func(workspace string) {
		if workspace != "" {
			s.SelectWorkspace(workspace)
		}
		s.SelectSession(m.SessionID)
		s.ActivePane.Set(PaneChat)
		// A title belongs to no message.
		if m.Sequence > 0 {
			s.JumpToTimelinePrompt(m.SessionID, m.Sequence)
		}
	}
	if m.HostID == "" {
		open(m.WorkspaceID)
		return
	}
	s.openOnRemoteHost(m.HostID, m.WorkspaceID, open)
}
