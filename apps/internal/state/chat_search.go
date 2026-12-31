package state

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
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

// chatSearchLimit bounds the matches of one computer.
const chatSearchLimit = 40

// searchHost asks one computer through call. A query that does not say archived: finds the archived conversations too, after all the others.
func searchHost(query string, limit int, call func(protocol.SearchSessionsRequest, *protocol.SearchSessionsResponse) error) ([]protocol.ChatSearchMatch, error) {
	const live, archived = "archived:" + protocol.SearchArchivedFalse + " ", "archived:" + protocol.SearchArchivedTrue + " "
	// The last archived: of a query counts, so one of the user's own overrides either.
	first, _ := protocol.ParseSearchQuery(live+query, time.Now())
	second, _ := protocol.ParseSearchQuery(archived+query, time.Now())
	if first.Archived == second.Archived {
		var res protocol.SearchSessionsResponse
		err := call(protocol.SearchSessionsRequest{Query: query, Limit: limit}, &res)
		return res.Matches, err
	}
	var res, old protocol.SearchSessionsResponse
	if err := call(protocol.SearchSessionsRequest{Query: live + query, Limit: limit}, &res); err != nil || len(res.Matches) >= limit {
		return res.Matches, err
	}
	err := call(protocol.SearchSessionsRequest{Query: archived + query, Limit: limit - len(res.Matches)}, &old)
	for i := range old.Matches {
		// A daemon of an earlier version does not say it.
		old.Matches[i].Archived = true
	}
	return append(res.Matches, old.Matches...), err
}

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
	// found and unasked are by place: the active computer, then hosts.
	found, unasked := make([][]ChatMatch, len(hosts)+1), make([]string, len(hosts)+1)
	left := len(hosts) + 1
	s.ChatSearching.Set(true)
	answer := func(place int, host RemoteHost, name string, matches []protocol.ChatSearchMatch, err error) {
		if s.chatSearch != run {
			return
		}
		left--
		if err != nil {
			unasked[place] = name
		}
		for _, m := range matches {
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
		var matches []protocol.ChatSearchMatch
		if cl != nil {
			ctx, cancel := context.WithTimeout(context.Background(), chatSearchTimeout)
			defer cancel()
			matches, err = searchHost(q, chatSearchLimit, func(req protocol.SearchSessionsRequest, res *protocol.SearchSessionsResponse) error {
				var err error
				*res, err = cl.SearchChats(ctx, req)
				return err
			})
		}
		s.Scope.Post(func() { answer(0, RemoteHost{}, active, matches, err) })
	}()
	if len(hosts) == 0 {
		return
	}
	ask := func() {
		if s.chatSearch != run {
			return
		}
		for i, h := range hosts {
			asks := core.Untracked(s.Scope, func() bool { return s.asks(h) })
			go func() {
				err := errNotConnected
				var matches []protocol.ChatSearchMatch
				if asks {
					ctx, cancel := context.WithTimeout(context.Background(), chatSearchTimeout)
					defer cancel()
					matches, err = searchHost(q, chatSearchLimit, func(req protocol.SearchSessionsRequest, res *protocol.SearchSessionsResponse) error {
						return s.callRemoteHost(ctx, h, protocol.MsgSessionSearchReq, req, res)
					})
				}
				s.Scope.Post(func() { answer(i+1, h, h.Name, matches, err) })
			}()
		}
	}
	// The timer must outlive the handler that typed.
	s.Scope.Run(func() { s.Scope.AfterFunc(chatSearchPause, ask) })
}

// watchChatSearch drops the matches when another computer becomes the active one, for which they would name the wrong computers, and searches again once that is connected.
func (s *AppState) watchChatSearch(cx *core.Scope) {
	searched, left := s.ActiveHostID.GetUntracked(), ""
	cx.Effect(func() {
		id, connected := s.ActiveHostID.Get(), s.ConnStatus.Get() == "connected"
		cx.Untrack(func() {
			if id == searched {
				return
			}
			query := s.ChatSearchQuery.Get()
			if connected && s.HostClient(id) != nil {
				searched, left = id, ""
				if strings.TrimSpace(query) != "" {
					s.SearchChats(query)
				}
				return
			}
			if left != id {
				left = id
				s.SearchChats("")
				s.ChatSearchQuery.Set(query)
			}
		})
	})
}

// SearchArchivedChats opens the conversation search on the archived conversations.
func (s *AppState) SearchArchivedChats() {
	s.SearchChats("archived:" + protocol.SearchArchivedTrue + " ")
	s.ChatSearchOpen.Set(true)
}

// OpenChatMatch opens the conversation of a match at the message that matched, on its own computer. An archived one can be read as it is and restored from there.
func (s *AppState) OpenChatMatch(m ChatMatch) {
	s.ChatSearchOpen.Set(false)
	open := func(workspace string) {
		if workspace != "" {
			s.SelectWorkspace(workspace)
		}
		s.SelectSession(m.SessionID)
		s.ActivePane.Set(PaneChat)
		if s.sessionUntracked(m.SessionID) == nil {
			s.readSession(m.SessionID)
		}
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

// readSession gets the record of a session that is in no list, as an archived one is, and gives the composer its settings if it is still on screen.
func (s *AppState) readSession(sessionID string) {
	cl, host := s.Client(), s.ActiveHostID.GetUntracked()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.GetSession(ctx, sessionID)
		s.Scope.Post(func() {
			if s.ActiveHostID.GetUntracked() != host {
				return
			}
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(snap)
			if s.SelectedSessionID.GetUntracked() == sessionID {
				s.Scope.Batch(func() { s.showSession(sessionID) })
			}
		})
	}()
}
