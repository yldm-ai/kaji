package state

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// controlArchiveLimit is how many archived tasks a host is asked for, the last changed first. Each takes about 1 KB.
	controlArchiveLimit = 500
	// controlArchiveDelay gathers the changes that have the archive read again, as many sessions can be archived at once.
	controlArchiveDelay   = time.Second
	controlArchiveTimeout = 15 * time.Second
)

// controlArchiveState is the bookkeeping of what the task ledgers say is archived. The session lists that the app keeps leave archived sessions out.
type controlArchiveState struct {
	records *core.Signal[[]protocol.TaskRecord]
	// loading is true while the ledgers are read, and again when they have to be read once more after that.
	loading, again bool
	stop           func() bool
}

func (c *ControlState) initArchive(cx *core.Scope) {
	s := c.app
	c.archive.records = core.NewSignalFunc(cx, []protocol.TaskRecord(nil), nil)
	c.Archive = core.NewMemoFunc(cx, func() []ControlRow {
		if !s.SinglePane.Get() {
			return nil
		}
		return BuildControlArchive(c.archive.records.Get(), s.ServerInfo.Get().ServerID, s.Workspaces.Get(), s.Sessions.Get(), s.RemoteHosts())
	}, nil)
	// A session that is archived or taken out of the archive changes how many the lists have.
	live := core.NewMemo(cx, func() int {
		n := 0
		count := func(sessions []protocol.SessionSnapshot) {
			for i := range sessions {
				if !sessions[i].Archived {
					n++
				}
			}
		}
		count(s.Sessions.Get())
		for _, h := range s.RemoteHosts() {
			count(h.Sessions)
		}
		return n
	})
	cx.Effect(func() {
		live.Get()
		if !s.SinglePane.Get() || s.ConnStatus.Get() != "connected" {
			return
		}
		cx.Untrack(func() {
			if c.archive.stop != nil {
				c.archive.stop()
			}
			c.archive.stop = cx.AfterFunc(controlArchiveDelay, c.LoadArchive)
		})
	})
}

// LoadArchive reads the archived tasks of every host again: the active daemon's ledger has those of the hosts it is linked to, and each other host the app is connected to answers for itself. A host that does not answer keeps what it said last.
func (c *ControlState) LoadArchive() {
	s := c.app
	if !s.SinglePane.GetUntracked() {
		return
	}
	if c.archive.loading {
		c.archive.again = true
		return
	}
	active := s.Client()
	if active == nil {
		return
	}
	type source struct {
		cl     *client.Client
		server string
	}
	from := []source{{active, s.ServerInfo.GetUntracked().ServerID}}
	for _, h := range core.Untracked(s.Scope, s.RemoteHosts) {
		if h.Hub {
			continue
		}
		if cl := s.backgroundClient(h.ID); cl != nil {
			from = append(from, source{cl, h.ServerID})
		}
	}
	c.archive.loading = true
	go func() {
		var lists [][]protocol.TaskRecord
		var servers []string
		for _, f := range from {
			ctx, cancel := context.WithTimeout(context.Background(), controlArchiveTimeout)
			res, err := f.cl.ListTasks(ctx, protocol.TaskListRequest{Statuses: []string{protocol.TaskArchived}, Limit: controlArchiveLimit})
			cancel()
			if err != nil {
				// A daemon from before the ledger, or a device that may not read it.
				continue
			}
			lists, servers = append(lists, res.Tasks), append(servers, f.server)
			if f.cl == active {
				for _, h := range res.Hosts {
					if h.SyncedAt != nil {
						servers = append(servers, h.ServerID)
					}
				}
			}
		}
		s.Scope.Post(func() {
			c.archive.loading = false
			c.archive.records.Set(mergeArchive(c.archive.records.GetUntracked(), lists, servers))
			if c.archive.again {
				c.archive.again = false
				c.LoadArchive()
			}
		})
	}()
}

// archiveServer is the daemon that has the task now.
func archiveServer(r protocol.TaskRecord) string { return cmp.Or(r.ContinuedOn, r.ServerID) }

// mergeArchive is what the ledgers in lists say is archived, each task once, and what was known before of the servers that did not answer.
func mergeArchive(known []protocol.TaskRecord, lists [][]protocol.TaskRecord, answered []string) []protocol.TaskRecord {
	at := map[string]int{}
	var out []protocol.TaskRecord
	add := func(r protocol.TaskRecord) {
		key := archiveServer(r) + "\x00" + cmp.Or(r.SessionID, r.ID)
		i, ok := at[key]
		switch {
		case !ok:
			at[key] = len(out)
			out = append(out, r)
		case r.UpdatedAt.After(out[i].UpdatedAt):
			out[i] = r
		}
	}
	for _, list := range lists {
		for _, r := range list {
			add(r)
		}
	}
	for _, r := range known {
		if !slices.Contains(answered, archiveServer(r)) {
			add(r)
		}
	}
	return out
}

// BuildControlArchive builds a row for each archived session, the last changed first: those of the ledger's records, and those of the active host, whose serverId is self, that are in its lists and not in the ledger yet. A session that goes on again is a row of BuildControlList and left out here.
func BuildControlArchive(records []protocol.TaskRecord, self string, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, remote []RemoteHost) []ControlRow {
	spaces := make(map[string]int, len(workspaces))
	for i := range workspaces {
		spaces[workspaces[i].ID] = i
	}
	putAway := func(a *protocol.SessionSnapshot) bool {
		i, ok := spaces[a.WorkspaceID]
		return a.Archived || ok && workspaces[i].Archived
	}
	hosts := make(map[string]int, len(remote))
	// known are the sessions that have a row already, or are none of the archive, by host.
	known := map[string]bool{}
	keyOf := func(host, id string) string {
		if host == "" {
			return id
		}
		return RemoteHostKey(host, id)
	}
	for i := range sessions {
		if !putAway(&sessions[i]) {
			known[sessions[i].ID] = true
		}
	}
	for i := range remote {
		hosts[remote[i].ServerID] = i
		for j := range remote[i].Sessions {
			if a := &remote[i].Sessions[j]; !a.Archived {
				known[keyOf(remote[i].ID, a.ID)] = true
			}
		}
	}
	var out []ControlRow
	add := func(r ControlRow) {
		key := keyOf(r.HostID, r.Session.ID)
		if known[key] {
			return
		}
		known[key] = true
		r.Key, r.Kind, r.Status = "archived:"+key, AttentionIdle, protocol.TaskArchived
		out = append(out, r)
	}
	for _, t := range records {
		if t.SessionID == "" || t.Status != protocol.TaskArchived {
			continue
		}
		title := cmp.Or(t.Title, t.Prompt, t.SessionID)
		row := ControlRow{
			HostName:  t.HostName,
			Workspace: protocol.Workspace{ID: t.WorkspaceID, Title: title, Branch: t.Branch, Archived: true},
			Session: protocol.SessionSnapshot{ID: t.SessionID, WorkspaceID: t.WorkspaceID, Title: title, Provider: t.Provider, Model: t.Model, Archived: true,
				LastUserText: t.Prompt, LastError: t.Failure, UpdatedAt: t.UpdatedAt},
			At: t.UpdatedAt,
		}
		switch server := archiveServer(t); {
		case server == self:
			row.HostName = ""
			if i, ok := spaces[t.WorkspaceID]; ok {
				row.Workspace.ProjectID = workspaces[i].ProjectID
			}
		default:
			row.HostID, row.Offline = server, t.HostOffline
			if i, ok := hosts[server]; ok {
				row.HostID, row.HostName, row.Offline = remote[i].ID, remote[i].Name, remote[i].Status == RemoteOffline
			}
		}
		add(row)
	}
	for i := range sessions {
		a := &sessions[i]
		if !putAway(a) || a.SideChatOf != "" || a.LastSequence == 0 {
			continue
		}
		row := ControlRow{Workspace: protocol.Workspace{ID: a.WorkspaceID, Title: a.Title, Archived: true}, Session: *a, At: a.UpdatedAt}
		if j, ok := spaces[a.WorkspaceID]; ok {
			row.Workspace.ProjectID = workspaces[j].ProjectID
			row.Workspace.Title = cmp.Or(a.Title, workspaces[j].Title)
		}
		add(row)
	}
	slices.SortStableFunc(out, func(a, b ControlRow) int {
		return cmp.Or(b.At.Compare(a.At), strings.Compare(a.Key, b.Key))
	})
	return out
}

// openArchived shows the conversation of archived row r, on its host. The lists have no archived session, so it is read first.
func (s *AppState) openArchived(r ControlRow) {
	if r.HostID == "" {
		s.showArchived(r.Workspace.ID, r.Session.ID)
		return
	}
	h, ok := s.RemoteSessions.GetUntracked()[r.HostID]
	var entry HostEntry
	if ok {
		entry, ok = s.remoteHostEntry(h)
	}
	if !ok {
		s.NotifyInfo(locales.NotifyTargetNotFound(s.Scope, cmp.Or(r.HostName, r.HostID)))
		return
	}
	s.openOnHost(entry, r.Workspace.ID, func(ws string) { s.showArchived(ws, r.Session.ID) })
}

func (s *AppState) showArchived(wsID, sessionID string) {
	if s.OpenSession(sessionID) {
		return
	}
	cl, host := s.Client(), s.ActiveHostID.GetUntracked()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.GetSession(ctx, sessionID)
		s.Scope.Post(func() {
			switch {
			case err != nil:
				s.NotifyError(err.Error())
			case s.ActiveHostID.GetUntracked() == host:
				s.upsertSession(snap)
				s.OpenSession(sessionID)
			}
		})
	}()
}
