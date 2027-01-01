package state

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Session references (T3 Code ThreadLinkPicker.tsx, Alma's thread mentions, drag to mention and Copy thread as link): the composer references any session of this host, archived or not, or of a connected host, by an @session:<ref> mention that attaches the session as a chip. The session that receives the prompt reads it with read_session or get_session_activity.

const (
	// sessionRefCandidatesMax caps the sessions the @ suggestions consider.
	sessionRefCandidatesMax = 30
	// remoteSessionRefsTTL is how long the session lists of connected hosts are reused for suggestions before they are fetched again.
	remoteSessionRefsTTL = 30 * time.Second
	// remoteSessionRefsTimeout bounds fetching one host's session list.
	remoteSessionRefsTimeout = 5 * time.Second
)

// SessionRefDrag is what dragging a sidebar row carries: dropping it on the composer mentions the row's session, dropping it on the chat's right edge opens workspace WorkspaceID in the session split (SessionSplitDrag), and dropping it on a topic of the list moves the workspace there.
type SessionRefDrag struct {
	SessionID   string
	Title       string
	WorkspaceID string
}

// SessionRefCandidate is a session the @ suggestions offer: Ref is what its mention names, Detail its workspace, or its host for a session on a connected host.
type SessionRefCandidate struct {
	Ref      string
	Title    string
	Detail   string
	Archived bool
	Remote   bool
}

// remoteSessionRefs caches the session lists of the connected hosts, by host ID, as client, the connection to the active host, gave them.
type remoteSessionRefs struct {
	client  *client.Client
	hosts   map[string]remoteSessionList
	fetched time.Time
	loading bool
}

type remoteSessionList struct {
	serverID string
	name     string
	sessions []protocol.SessionSnapshot
}

// SessionMention is the draft token that references a session: its ID on this host, <serverId>/<sessionId> on a connected host.
func SessionMention(ref string) string { return "@session:" + ref }

// normalizeSessionRef reads a reference and drops the server ID when it names this host, so a mention and a chip of the same session compare equal; ok is false for a malformed reference.
func (s *AppState) normalizeSessionRef(ref string) (serverID, sessionID string, ok bool) {
	serverID, sessionID, ok = protocol.ParseSessionRef(ref)
	if ok && serverID != "" && serverID == s.ServerInfo.GetUntracked().ServerID {
		serverID = ""
	}
	return serverID, sessionID, ok
}

// connectedHost returns the connected host of the active daemon with serverID.
func (s *AppState) connectedHost(serverID string) (protocol.ConnectedHost, bool) {
	for _, h := range s.HubHosts.GetUntracked() {
		if h.ServerID == serverID && !h.Disabled {
			return h, true
		}
	}
	return protocol.ConnectedHost{}, false
}

// SessionRefCandidates lists the sessions the composer on screen can reference whose title or workspace matches query: this host's active sessions, then its archived ones, each most recently updated first, then, for queries of two or more characters, the sessions of connected hosts. The session on screen is left out.
func (s *AppState) SessionRefCandidates(query string) []SessionRefCandidate {
	q := strings.ToLower(strings.TrimSpace(query))
	matcher := newLowerQueryMatcher(q)
	hasQ := q != ""
	selected := s.SelectedSessionID.GetUntracked()
	workspaces := s.Workspaces.GetUntracked()
	titles := make(map[string]string, len(workspaces))
	for i := range workspaces {
		titles[workspaces[i].ID] = workspaces[i].Title
	}
	type sessKey struct {
		idx  int
		sec  int64
		nsec int32
	}
	sortNewest := func(keys []sessKey) {
		if len(keys) > 1 {
			slices.SortStableFunc(keys, func(a, b sessKey) int {
				if a.sec != b.sec {
					if b.sec < a.sec {
						return -1
					}
					return 1
				}
				if a.nsec != b.nsec {
					if b.nsec < a.nsec {
						return -1
					}
					return 1
				}
				return 0
			})
		}
	}
	sessions := s.Sessions.GetUntracked()
	var activeBuf, archivedBuf [64]sessKey
	active := activeBuf[:0]
	archived := archivedBuf[:0]
	for i := range sessions {
		a := &sessions[i]
		if a.ID == selected {
			continue
		}
		if hasQ && !matcher.matches(a.Title) && !matcher.matches(titles[a.WorkspaceID]) {
			continue
		}
		k := sessKey{idx: i, sec: a.UpdatedAt.Unix(), nsec: int32(a.UpdatedAt.Nanosecond())}
		if a.Archived {
			archived = append(archived, k)
		} else {
			active = append(active, k)
		}
	}
	sortNewest(active)
	want := min(len(active)+len(archived), sessionRefCandidatesMax)
	out := make([]SessionRefCandidate, 0, want)
	for _, k := range active {
		if len(out) == sessionRefCandidatesMax {
			break
		}
		a := &sessions[k.idx]
		out = append(out, SessionRefCandidate{Ref: a.ID, Title: a.Title, Detail: titles[a.WorkspaceID], Archived: false})
	}
	if len(out) < sessionRefCandidatesMax && len(archived) > 0 {
		sortNewest(archived)
		for _, k := range archived {
			if len(out) == sessionRefCandidatesMax {
				break
			}
			a := &sessions[k.idx]
			out = append(out, SessionRefCandidate{Ref: a.ID, Title: a.Title, Detail: titles[a.WorkspaceID], Archived: true})
		}
	}
	if utf8.RuneCountInString(q) >= 2 {
		s.refreshRemoteSessionRefs()
		if len(out) < sessionRefCandidatesMax {
			var remoteBuf [64]sessKey
			for _, h := range s.HubHosts.GetUntracked() {
				if len(out) == sessionRefCandidatesMax {
					break
				}
				list, ok := s.Chat.remoteRefs.hosts[h.ID]
				if !ok || h.Disabled || len(list.sessions) == 0 {
					continue
				}
				nameMatches := !hasQ || matcher.matches(list.name)
				rKeys := remoteBuf[:0]
				for i := range list.sessions {
					a := &list.sessions[i]
					if nameMatches || matcher.matches(a.Title) {
						rKeys = append(rKeys, sessKey{idx: i, sec: a.UpdatedAt.Unix(), nsec: int32(a.UpdatedAt.Nanosecond())})
					}
				}
				sortNewest(rKeys)
				for _, k := range rKeys {
					if len(out) == sessionRefCandidatesMax {
						break
					}
					a := &list.sessions[k.idx]
					out = append(out, SessionRefCandidate{Ref: protocol.SessionRef(list.serverID, a.ID), Title: a.Title, Detail: list.name, Archived: a.Archived, Remote: true})
				}
			}
		}
	}
	return out
}

// refreshRemoteSessionRefs fetches the session lists of the online connected hosts through the active daemon's host links, unless a fetch is running or the last one is recent. Sessions without the owner's access cannot route calls; their suggestions keep to this host. The lists are offered from the next query on, since the composer asks for suggestions once per query.
func (s *AppState) refreshRemoteSessionRefs() {
	r := &s.Chat.remoteRefs
	cl := s.Client()
	if cl != nil && r.client != cl {
		// Another computer has other hosts, and what is under way for the one before does not count for it.
		r.client, r.loading, r.fetched = cl, false, time.Time{}
	}
	if cl == nil || r.loading || time.Since(r.fetched) < remoteSessionRefsTTL {
		return
	}
	self := s.ServerInfo.GetUntracked().ServerID
	var hosts []protocol.ConnectedHost
	for _, h := range s.HubHosts.GetUntracked() {
		if h.Status == "online" && !h.Disabled && h.ServerID != "" && h.ServerID != self {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		return
	}
	r.loading = true
	go func() {
		lists := map[string]remoteSessionList{}
		for _, h := range hosts {
			ctx, cancel := context.WithTimeout(context.Background(), remoteSessionRefsTimeout)
			var sessions []protocol.SessionSnapshot
			err := cl.RouteCall(ctx, h.ID, protocol.MsgFetchSessionsReq, map[string]any{"includeArchived": true}, &sessions)
			cancel()
			if err == nil {
				lists[h.ID] = remoteSessionList{serverID: h.ServerID, name: h.Name, sessions: sessions}
			}
		}
		s.Scope.Post(func() {
			if r.client != cl {
				return
			}
			r.loading = false
			r.fetched = time.Now()
			r.hosts = lists
		})
	}()
}

// remoteSessionTitle returns the title of a session of a connected host from the suggestion lists.
func (s *AppState) remoteSessionTitle(serverID, sessionID string) (string, bool) {
	for _, list := range s.Chat.remoteRefs.hosts {
		if list.serverID != serverID {
			continue
		}
		for _, a := range list.sessions {
			if a.ID == sessionID {
				return a.Title, true
			}
		}
	}
	return "", false
}

// AttachSessionRef adds a reference to another session to the composer on screen: a session of this host, archived or not, or of a connected host (<serverId>/<sessionId>). The session receives its identity only, with instructions to read it through read_session or get_session_activity.
func (s *AppState) AttachSessionRef(ref string) {
	serverID, sessionID, ok := s.normalizeSessionRef(ref)
	if !ok {
		return
	}
	key := protocol.SessionRef(serverID, sessionID)
	att := protocol.SessionAttachment{Type: protocol.AttachmentSessionRef, Path: key, MimeType: "application/kaji-session-ref"}
	if serverID == "" {
		if sessionID == s.SelectedSessionID.GetUntracked() {
			return
		}
		i := slices.IndexFunc(s.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool { return a.ID == sessionID })
		if i < 0 {
			return
		}
		att.Name = s.Sessions.GetUntracked()[i].Title
	} else {
		if _, ok := s.connectedHost(serverID); !ok {
			return
		}
		title, known := s.remoteSessionTitle(serverID, sessionID)
		att.Name = title
		if !known {
			// A pasted or typed link names a session the suggestions have not listed: the chip shows its ID until the host answers.
			att.Name = sessionID
			s.lookupRemoteSessionRef(serverID, sessionID, key)
		}
	}
	delete(s.Chat.removedSessionRefs, key)
	s.attachOnce(att)
}

// lookupRemoteSessionRef asks the connected host serverID for a session's title and renames the chip key, which the composer on screen may still hold.
func (s *AppState) lookupRemoteSessionRef(serverID, sessionID, key string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteSessionRefsTimeout)
		defer cancel()
		var ag protocol.SessionSnapshot
		if err := cl.RouteCall(ctx, serverID, protocol.MsgFetchSessionReq, map[string]string{"sessionId": sessionID}, &ag); err != nil || ag.Title == "" {
			return
		}
		s.Scope.Post(func() {
			atts := slices.Clone(s.PendingAttachments.GetUntracked())
			for i, a := range atts {
				if a.Type == protocol.AttachmentSessionRef && a.Path == key {
					atts[i].Name = ag.Title
					s.PendingAttachments.Set(atts)
					return
				}
			}
		})
	}()
}

// attachMentionedSessions attaches the sessions the draft mentions with SessionMention, except those the user detached while their mention stays. An @ suggestion, a dropped session, Reference in prompt and a pasted session link all put the mention into the draft, so the draft's mentions are the one source of what is attached.
func (s *AppState) attachMentionedSessions(draft string) {
	if !strings.Contains(draft, "@session:") {
		if len(s.Chat.removedSessionRefs) > 0 {
			clear(s.Chat.removedSessionRefs)
		}
		return
	}
	present := map[string]bool{}
	for _, m := range protocol.SessionRefTokenPattern.FindAllStringSubmatch(draft, -1) {
		if serverID, sessionID, ok := s.normalizeSessionRef(m[1]); ok {
			present[protocol.SessionRef(serverID, sessionID)] = true
		}
	}
	for id := range s.Chat.removedSessionRefs {
		if !present[id] {
			delete(s.Chat.removedSessionRefs, id)
		}
	}
	for ref := range present {
		if !s.Chat.removedSessionRefs[ref] {
			s.AttachSessionRef(ref)
		}
	}
}

// sessionLinkInDraft finds session links (kaji://h/<serverId>/session/<sessionId>, or paseo://) in a draft, with any query or fragment, which makes a link a prompt link instead.
var sessionLinkInDraft = regexp.MustCompile(`(?:kaji|paseo)://h/[^\s/?#]+/session/[^\s/?#]+(?:[/?#]\S*)?`)

// rewriteSessionLinks turns the session links a draft edit brings in into @session mentions, which attach the sessions as chips. A link is rewritten once it is complete: followed by whitespace, or pasted whole at the end of the draft; one typed character by character waits for the space after it. Prompt links and links to hosts that are not connected stay as written.
func (s *AppState) rewriteSessionLinks(prev, next string) string {
	if !strings.Contains(next, "://h/") {
		return next
	}
	locs := sessionLinkInDraft.FindAllStringIndex(next, -1)
	for k := len(locs) - 1; k >= 0; k-- {
		start, end := locs[k][0], locs[k][1]
		link := next[start:end]
		if end < len(next) {
			if r, _ := utf8.DecodeRuneInString(next[end:]); !unicode.IsSpace(r) {
				continue
			}
		} else if strings.Contains(prev, link[:len(link)-1]) {
			continue
		}
		dl := ParseSessionDeepLink(link)
		if dl == nil || !protocol.ValidSessionRefPart(dl.ServerID) || !protocol.ValidSessionRefPart(dl.SessionID) {
			continue
		}
		serverID, sessionID, _ := s.normalizeSessionRef(protocol.SessionRef(dl.ServerID, dl.SessionID))
		if serverID != "" {
			if _, ok := s.connectedHost(serverID); !ok {
				continue
			}
		}
		next = next[:start] + SessionMention(protocol.SessionRef(serverID, sessionID)) + next[end:]
	}
	return next
}

// SessionLink is the link that opens sessionID on the active host, kaji://h/<serverId>/session/<sessionId>; pasted into a composer it becomes a mention.
func (s *AppState) SessionLink(sessionID string) string {
	return BuildSessionDeepLink(s.ServerInfo.GetUntracked().ServerID, sessionID)
}

// CopySessionLink puts sessionID's link on the clipboard with a notice.
func (s *AppState) CopySessionLink(sessionID string) {
	if sessionID == "" {
		return
	}
	s.Scope.SetClipboard(s.SessionLink(sessionID))
	s.NotifyInfo(locales.ComposerSessionLinkCopied(s.Scope))
}

// CopySessionID puts sessionID itself on the clipboard with a notice, for a command line or a message that names the session.
func (s *AppState) CopySessionID(sessionID string) {
	if sessionID == "" {
		return
	}
	s.Scope.SetClipboard(sessionID)
	s.NotifyInfo(locales.SessionIdCopied(s.Scope))
}

// MentionSession adds a mention of sessionID to the end of the composer on screen, which attaches the session; the session on screen cannot mention itself.
func (s *AppState) MentionSession(sessionID string) {
	if sessionID == "" || sessionID == s.SelectedSessionID.GetUntracked() {
		return
	}
	draft := s.ComposerDraft.GetUntracked()
	if draft != "" && !strings.HasSuffix(draft, " ") && !strings.HasSuffix(draft, "\n") {
		draft += " "
	}
	s.UpdateComposerDraft(draft + SessionMention(sessionID) + " ")
}

// WorkspaceSessionID is the session a workspace row stands for: its most recently updated active top-level session that is no side chat, else its most recently updated session (an archived workspace keeps its archived sessions).
func (s *AppState) WorkspaceSessionID(wsID string) string {
	var best, fallback *protocol.SessionSnapshot
	sessions := s.Sessions.Get()
	for i := range sessions {
		a := &sessions[i]
		if a.WorkspaceID != wsID {
			continue
		}
		if fallback == nil || a.UpdatedAt.After(fallback.UpdatedAt) {
			fallback = a
		}
		if !a.Archived && a.ParentSessionID == "" && a.SideChatOf == "" && (best == nil || a.UpdatedAt.After(best.UpdatedAt)) {
			best = a
		}
	}
	switch {
	case best != nil:
		return best.ID
	case fallback != nil:
		return fallback.ID
	}
	return ""
}

// SessionRefChipLink is the deep link a sent message's session reference chip opens.
func (s *AppState) SessionRefChipLink(ref string) SessionDeepLink {
	serverID, sessionID, _ := protocol.ParseSessionRef(ref)
	if serverID == "" {
		serverID = s.ServerInfo.GetUntracked().ServerID
	}
	return SessionDeepLink{ServerID: serverID, SessionID: sessionID}
}
