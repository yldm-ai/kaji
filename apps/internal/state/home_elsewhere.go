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
	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteProjectsAfter is how long the projects of a remote host are used before they are listed again. A workspace of an unknown project has them listed at once.
const remoteProjectsAfter = 5 * time.Minute

// remoteBotsAfter is how long the bots of a polled remote host are used before they are listed again.
const remoteBotsAfter = time.Minute

// botsDue reports whether the bots of h are listed with its next poll.
func (h RemoteHost) botsDue(now time.Time) bool {
	return h.BotsFetched.IsZero() || now.Sub(h.BotsFetched) >= remoteBotsAfter
}

// setRemoteBots records the bots of a remote host.
func (s *AppState) setRemoteBots(id string, bots []protocol.Bot) {
	s.updateRemoteHost(id, func(h *RemoteHost) { h.Bots, h.BotsFetched = bots, s.Scope.Now() })
}

// applyRemoteBotChanged applies a bot.changed event streamed by a background host.
func (s *AppState) applyRemoteBotChanged(id string, ev protocol.BotChangedEvent) {
	if !ev.Deleted && ev.Bot == nil {
		return
	}
	s.updateRemoteHost(id, func(h *RemoteHost) {
		h.Bots = withBotChanged(h.Bots, ev)
	})
}

// projectsDue reports whether the projects of h are listed with its next poll.
func (h RemoteHost) projectsDue(workspaces []protocol.Workspace, now time.Time) bool {
	if h.ProjectsFetched.IsZero() || now.Sub(h.ProjectsFetched) >= remoteProjectsAfter {
		return true
	}
	if len(workspaces) == 0 {
		return false
	}
	if len(workspaces) > 8 && len(h.Projects) > 8 {
		known := make(map[string]struct{}, len(h.Projects))
		for i := range h.Projects {
			known[h.Projects[i].ID] = struct{}{}
		}
		for i := range workspaces {
			if pid := workspaces[i].ProjectID; pid != "" {
				if _, ok := known[pid]; !ok {
					return true
				}
			}
		}
		return false
	}
	for i := range workspaces {
		pid := workspaces[i].ProjectID
		if pid == "" {
			continue
		}
		found := false
		for j := range h.Projects {
			if h.Projects[j].ID == pid {
				found = true
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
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
	latest := make(map[string]time.Time, len(h.Projects))
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if w.UpdatedAt.After(latest[w.ProjectID]) {
			latest[w.ProjectID] = w.UpdatedAt
		}
	}
	out := make([]HomeProject, 0, len(h.Projects))
	for i := range h.Projects {
		p := h.Projects[i]
		entry := HomeProject{Project: p, Branch: p.DefaultBranch, Latest: latest[p.ID], Host: h.Name}
		entry.Project.ID = RemoteHostKey(h.ID, p.ID)
		repo, _ := ParseRepoRef(p.RemoteURL)
		entry.Owner, _, _ = strings.Cut(repo, "/")
		out = append(out, entry)
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, byActivity)
	}
	return out
}

func byActivity(a, b HomeProject) int {
	return cmp.Or(b.Latest.Compare(a.Latest), strings.Compare(a.Project.Name, b.Project.Name), strings.Compare(a.Host, b.Host), strings.Compare(a.Project.Path, b.Project.Path))
}

// ProjectsElsewhereKey is the key of the group that ProjectsElsewhere is in a project list.
const ProjectsElsewhereKey = "elsewhere"

type repoBucketKey struct {
	local bool
	host  string
	path  string
}

type repoPortEntry struct {
	family string
	port   string
}

func parsedRepoBucket(r gitremote.Remote) (repoBucketKey, repoPortEntry) {
	if r.Local() {
		return repoBucketKey{local: true, path: r.Path}, repoPortEntry{}
	}
	p := r.Path
	if r.Host == "github.com" {
		p = strings.ToLower(p)
	}
	fam := r.Scheme
	switch fam {
	case "http", "https":
		fam = "http"
	case "ssh", "git+ssh":
		fam = "ssh"
	}
	port := r.Port
	switch r.Scheme {
	case "ssh", "git+ssh":
		if port == "22" {
			port = ""
		}
	case "http":
		if port == "80" {
			port = ""
		}
	case "https":
		if port == "443" {
			port = ""
		}
	case "git":
		if port == "9418" {
			port = ""
		}
	}
	return repoBucketKey{host: r.Host, path: p}, repoPortEntry{family: fam, port: port}
}

type repoBucketVal struct {
	first repoPortEntry
	more  []repoPortEntry
}

func sameRepoBucket(v repoBucketVal, has bool, local bool, cand repoPortEntry) bool {
	if !has {
		return false
	}
	if local {
		return true
	}
	if v.first.family != cand.family || v.first.port == cand.port {
		return true
	}
	for _, s := range v.more {
		if s.family != cand.family || s.port == cand.port {
			return true
		}
	}
	return false
}

func addRepoBucket(seen map[repoBucketKey]repoBucketVal, k repoBucketKey, pe repoPortEntry) {
	if v, ok := seen[k]; ok {
		v.more = append(v.more, pe)
		seen[k] = v
		return
	}
	seen[k] = repoBucketVal{first: pe}
}

// ProjectsElsewhere are the projects that query leaves of the other computers that answer and that this one has no clone of (tracked). A repository that several of them have is there once, from the computer that worked on it last. SetProject takes their IDs too.
func (h *HomeState) ProjectsElsewhere(query string) []HomeProject {
	host, b, here := h.app.ActiveHostID.Get(), h.dispatches.Get(), h.app.Projects.Get()
	matcher := NewSearchMatcher(query)
	remotes := h.app.RemoteHosts()
	total := 0
	for i := range remotes {
		if remotes[i].Status != RemoteOffline {
			total += len(remotes[i].Projects)
		}
	}
	if total == 0 {
		return nil
	}
	all := make([]HomeProject, 0, total)
	for i := range remotes {
		if remotes[i].Status != RemoteOffline {
			all = append(all, projectsOf(remotes[i])...)
		}
	}
	if len(all) > 1 {
		slices.SortStableFunc(all, byActivity)
	}
	seenRepos := make(map[repoBucketKey]repoBucketVal, len(here)+len(all))
	for i := range here {
		if r, ok := gitremote.Parse(here[i].RemoteURL); ok {
			k, pe := parsedRepoBucket(r)
			addRepoBucket(seenRepos, k, pe)
		}
	}
	out := make([]HomeProject, 0, len(all))
	for i := range all {
		entry := &all[i]
		p := &entry.Project
		r, parsed := gitremote.Parse(p.RemoteURL)
		var bk repoBucketKey
		var pe repoPortEntry
		if parsed {
			bk, pe = parsedRepoBucket(r)
			v, has := seenRepos[bk]
			if sameRepoBucket(v, has, bk.local, pe) {
				continue
			}
		}
		if !matcher.Matches4(p.Name, p.Path, p.RemoteURL, entry.Host) {
			continue
		}
		if parsed {
			addRepoBucket(seenRepos, bk, pe)
		}
		out = append(out, *entry)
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
