package state

import (
	"cmp"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// eachProjectSession visits every session that is not archived with the active host's project it belongs to, each once (tracked). A session of another host belongs to the project that is a clone of the same repository.
func (s *AppState) eachProjectSession(visit func(project string, src *sessionSource, a *protocol.SessionSnapshot)) {
	projects := s.Projects.Get()
	seen := map[sessionMergeKey]bool{}
	walk := func(src *sessionSource, workspaces []protocol.Workspace, projectOf func(string) string) {
		in := make(map[string]string, len(workspaces))
		for i := range workspaces {
			if w := &workspaces[i]; !w.Archived && w.ProjectID != "" {
				if id := projectOf(w.ProjectID); id != "" {
					in[w.ID] = id
				}
			}
		}
		for i := range src.sessions {
			a := &src.sessions[i]
			project := in[a.WorkspaceID]
			key := sessionMergeKey{serverID: src.serverID, id: a.ID}
			if a.Archived || project == "" || seen[key] {
				continue
			}
			seen[key] = true
			visit(project, src, a)
		}
	}
	walk(&sessionSource{serverID: cmp.Or(s.ServerInfo.Get().ServerID, s.ActiveHostID.Get()), name: s.ActiveHostName(), offline: s.Unreachable(), away: s.ActiveHostAway(), sessions: s.Sessions.Get()}, s.Workspaces.Get(), func(id string) string { return id })
	for _, h := range s.RemoteHosts() {
		same := make(map[string]string, len(h.Projects))
		for i := range h.Projects {
			if j := slices.IndexFunc(projects, func(p protocol.Project) bool { return sameRepo(p, h.Projects[i]) }); j >= 0 {
				same[h.Projects[i].ID] = projects[j].ID
			}
		}
		if len(same) > 0 {
			off := h.Status == RemoteOffline
			walk(&sessionSource{serverID: cmp.Or(h.ServerID, h.ID), name: h.Name, offline: off, away: off, sessions: h.Sessions}, h.Workspaces, func(id string) string { return same[id] })
		}
	}
}

// ProjectSessionCounts is how many sessions ProjectSessions lists for each project (tracked).
func (s *AppState) ProjectSessionCounts() map[string]int {
	out := map[string]int{}
	s.eachProjectSession(func(project string, _ *sessionSource, _ *protocol.SessionSnapshot) { out[project]++ })
	return out
}

// ProjectSessions are the sessions of project id on every host, in the order of SessionGroups and there the one that changed last first (tracked).
func (s *AppState) ProjectSessions(id string) []SessionEntry {
	var out []SessionEntry
	s.eachProjectSession(func(project string, src *sessionSource, a *protocol.SessionSnapshot) {
		if project == id {
			e := src.entry(a)
			e.Known = true
			out = append(out, e)
		}
	})
	slices.SortFunc(out, func(a, b SessionEntry) int {
		return cmp.Or(
			cmp.Compare(slices.Index(SessionGroups, a.Category()), slices.Index(SessionGroups, b.Category())),
			b.Updated.Compare(a.Updated),
			cmp.Compare(a.Key(), b.Key()),
		)
	})
	return out
}
