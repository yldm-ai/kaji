package state

import (
	"cmp"
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteProjectsAfter is how long the projects of a remote host are used before they are listed again. A workspace of an unknown project has them listed at once.
const remoteProjectsAfter = 5 * time.Minute

// projectsDue reports whether the projects of h are listed with its next poll.
func (h RemoteHost) projectsDue(workspaces []protocol.Workspace, now time.Time) bool {
	return h.ProjectsFetched.IsZero() || now.Sub(h.ProjectsFetched) >= remoteProjectsAfter || slices.ContainsFunc(workspaces, func(w protocol.Workspace) bool {
		return w.ProjectID != "" && !slices.ContainsFunc(h.Projects, func(p protocol.Project) bool { return p.ID == w.ProjectID })
	})
}

// setRemoteProjects records the projects of a remote host.
func (s *AppState) setRemoteProjects(id string, projects []protocol.Project) {
	s.updateRemoteHost(id, func(h *RemoteHost) { h.Projects, h.ProjectsFetched = projects, s.Scope.Now() })
}

// upsertRemoteProject applies a project update a background session streamed.
func (s *AppState) upsertRemoteProject(id string, p protocol.Project) {
	s.updateRemoteHost(id, func(h *RemoteHost) {
		list := slices.Clone(h.Projects)
		if i := slices.IndexFunc(list, func(x protocol.Project) bool { return x.ID == p.ID }); i >= 0 {
			list[i] = p
		} else {
			list = append(list, p)
		}
		h.Projects = list
	})
}

// removeRemoteProject takes a project off the list of remote host id.
func (s *AppState) removeRemoteProject(id, project string) {
	s.updateRemoteHost(id, func(h *RemoteHost) {
		h.Projects = slices.DeleteFunc(slices.Clone(h.Projects), func(p protocol.Project) bool { return p.ID == project })
	})
}

// projectRemoved applies what the daemon of host said about a project that is no longer in Kaji: host is "" for the active one, else a saved host with a background session.
func (s *AppState) projectRemoved(host string, data []byte) {
	var ev protocol.ProjectRemovedEvent
	if json.Unmarshal(data, &ev) != nil || ev.ProjectID == "" {
		return
	}
	switch {
	case ev.HostID != "":
		// The IDs of connected hosts are those of the daemon that is linked to them.
		if h, ok := s.RemoteSessions.GetUntracked()[ev.HostID]; ok && h.Hub && h.Through == host {
			s.removeRemoteProject(ev.HostID, ev.ProjectID)
		}
	case host != "":
		s.removeRemoteProject(host, ev.ProjectID)
	default:
		s.projectWrites.mark(ev.ProjectID)
		s.Projects.Set(slices.DeleteFunc(slices.Clone(s.Projects.GetUntracked()), func(p protocol.Project) bool { return p.ID == ev.ProjectID }))
	}
}

// elsewhere finds the remote host and the project that key names, which RemoteHostKey made of both IDs (tracked).
func (s *AppState) elsewhere(key string) (RemoteHost, protocol.Project, bool) {
	host, id := SplitRemoteHostKey(key)
	if host == "" {
		return RemoteHost{}, protocol.Project{}, false
	}
	h, ok := s.RemoteHost(host)
	if i := slices.IndexFunc(h.Projects, func(p protocol.Project) bool { return p.ID == id }); ok && i >= 0 {
		return h, h.Projects[i], true
	}
	return RemoteHost{}, protocol.Project{}, false
}

// sameRepo reports whether two projects are clones of one repository.
func sameRepo(a, b protocol.Project) bool {
	return gitremote.Same(a.RemoteURL, b.RemoteURL)
}

// projectsOf are the projects of h as Home's project list shows them, the one worked on last first.
func projectsOf(h RemoteHost) []HomeProject {
	latest := map[string]time.Time{}
	for _, w := range h.Workspaces {
		if w.UpdatedAt.After(latest[w.ProjectID]) {
			latest[w.ProjectID] = w.UpdatedAt
		}
	}
	out := make([]HomeProject, 0, len(h.Projects))
	for _, p := range h.Projects {
		entry := HomeProject{Project: p, Branch: p.DefaultBranch, Latest: latest[p.ID], Host: h.Name}
		entry.Project.ID = RemoteHostKey(h.ID, p.ID)
		repo, _ := ParseRepoRef(p.RemoteURL)
		entry.Owner, _, _ = strings.Cut(repo, "/")
		out = append(out, entry)
	}
	slices.SortStableFunc(out, byActivity)
	return out
}

func byActivity(a, b HomeProject) int {
	return cmp.Or(b.Latest.Compare(a.Latest), strings.Compare(a.Project.Name, b.Project.Name), strings.Compare(a.Host, b.Host), strings.Compare(a.Project.Path, b.Project.Path))
}

// ProjectsElsewhereKey is the key of the group that ProjectsElsewhere is in a project list.
const ProjectsElsewhereKey = "elsewhere"

// ProjectsElsewhere are the projects that query leaves of the other computers that answer and that this one has no clone of (tracked). A repository that several of them have is there once, from the computer that worked on it last. SetProject takes their IDs too.
func (h *HomeState) ProjectsElsewhere(query string) []HomeProject {
	host, b, here := h.app.ActiveHostID.Get(), h.dispatches.Get(), h.app.Projects.Get()
	matcher := NewSearchMatcher(query)
	var all []HomeProject
	for _, r := range h.app.RemoteHosts() {
		if r.Status != RemoteOffline {
			all = append(all, projectsOf(r)...)
		}
	}
	slices.SortStableFunc(all, byActivity)
	var out []HomeProject
	for _, entry := range all {
		p := entry.Project
		if slices.ContainsFunc(here, func(x protocol.Project) bool { return sameRepo(x, p) }) || slices.ContainsFunc(out, func(x HomeProject) bool { return sameRepo(x.Project, p) }) {
			continue
		}
		if !matcher.Matches4(p.Name, p.Path, p.RemoteURL, entry.Host) {
			continue
		}
		out = append(out, entry)
	}
	for i := range out {
		key := homeKey(host, &out[i].Project)
		out[i].Draft = b.Drafts[key] != "" || len(b.Attachments[key]) > 0
		out[i].Branch = cmp.Or(b.Branches[key], out[i].Branch)
	}
	return out
}

// Elsewhere is the computer that Home's project is on when that is not the active one (tracked).
func (h *HomeState) Elsewhere() (RemoteHost, bool) {
	p := h.Project()
	if p == nil {
		return RemoteHost{}, false
	}
	host, _, ok := h.app.elsewhere(p.ID)
	return host, ok
}

// ProjectOn is the ID of the project that a task for p, which may be nil, works in on the computer with this serverId: its clone of the same repository, else the project it worked on last, "" when it has none (tracked).
func (h *HomeState) ProjectOn(server string, p *protocol.Project) string {
	var list []HomeProject
	if server == h.app.ServerInfo.Get().ServerID {
		list = h.ProjectChoices("")
	} else if i := slices.IndexFunc(h.app.RemoteHosts(), func(r RemoteHost) bool { return r.ServerID == server && r.Status != RemoteOffline }); server != "" && i >= 0 {
		list = projectsOf(h.app.RemoteHosts()[i])
	}
	if len(list) == 0 {
		return ""
	}
	if p != nil {
		if i := slices.IndexFunc(list, func(e HomeProject) bool { return sameRepo(e.Project, *p) }); i >= 0 {
			return list[i].Project.ID
		}
	}
	return list[0].Project.ID
}

// PlacedOn reports whether the active daemon passes a task in Home's project on to the computer with this serverId, or runs it itself (tracked).
func (h *HomeState) PlacedOn(server string) bool {
	if _, away := h.Elsewhere(); away || h.Project() == nil {
		return false
	}
	return server == h.app.ServerInfo.Get().ServerID || h.CanPlace() && slices.ContainsFunc(h.app.HubHosts.Get(), func(c protocol.ConnectedHost) bool { return !c.Disabled && c.ServerID == server })
}

// CanSendTo reports whether SendTo can start work on the computer with this serverId (tracked).
func (h *HomeState) CanSendTo(server string) bool {
	return h.PlacedOn(server) || h.ProjectOn(server, h.Project()) != ""
}

// StartWorkOn opens what starts a conversation, for the remote host id: the app stays where it is and sends the work there, or goes there when that computer has no project yet.
func (s *AppState) StartWorkOn(id string) {
	s.Scope.Untrack(func() {
		h, ok := s.RemoteHost(id)
		if ok && s.Home.CanSendTo(h.ServerID) {
			s.Home.SendTo(h.ServerID)
			if pages := s.Shell.Pages; pages != nil {
				pages.Compose(false)
			}
		} else if entry, found := s.remoteHostEntry(h); ok && found {
			s.StartOnHost(entry)
		}
	})
}

// MoveTo picks project id and brings the text of the dispatch bar along, unless a draft waits there or files belong to it.
func (h *HomeState) MoveTo(id string) {
	h.app.Scope.Untrack(func() {
		text := h.Draft()
		move := text != "" && len(h.Attachments()) == 0 && !h.Uploading()
		from := h.Project()
		h.SetProject(id)
		if move && h.Draft() == "" {
			h.SetDraft(text)
			if from != nil && from.ID != id {
				h.SetProject(from.ID)
				h.SetDraft("")
				h.SetProject(id)
			}
		}
	})
}

// callFor is how a request about project id goes to the computer that has it: host, or another one that the ID of a HomeProject names.
func (s *AppState) callFor(host, id string) func(time.Duration, func(context.Context, *client.Client) error) error {
	other, _ := SplitRemoteHostKey(id)
	var on RemoteHost
	var known bool
	s.Scope.Untrack(func() { on, known = s.RemoteHost(other) })
	return func(window time.Duration, fn func(context.Context, *client.Client) error) error {
		switch {
		case other == "":
			return s.callOnHost(host, window, fn)
		case !known:
			return errNotConnected
		}
		return s.callElsewhere(on, window, fn)
	}
}

// callElsewhere runs fn with a session on remote host h: the background session, or one for this call through the daemon that is linked to it.
func (s *AppState) callElsewhere(h RemoteHost, window time.Duration, fn func(context.Context, *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()
	if !h.Hub {
		cl := s.backgroundClient(h.ID)
		if cl == nil {
			return errNotConnected
		}
		return fn(ctx, cl)
	}
	entry := s.linkClient(h)
	if entry == nil {
		return errNotConnected
	}
	cl := client.New(client.Options{
		URL:        routedURL,
		ClientType: protocol.ClientDesktop,
		Dialer:     client.RouteDialer(entry, h.ServerID),
		ClientName: deviceName(),
		Platform:   runtime.GOOS,
		Language:   s.shownLanguage,
	}, client.EventHandlers{})
	defer func() { _ = cl.Close() }()
	if err := cl.Connect(ctx); err != nil {
		return err
	}
	return fn(ctx, cl)
}
