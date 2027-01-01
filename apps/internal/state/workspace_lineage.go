package state

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Sidebar provenance filters (Orca sidebar layout filters): each one hides the workspaces of one origin from the workspace list.
const (
	// SidebarHideAutomation hides the per-run workspaces schedules create.
	SidebarHideAutomation = "automation"
	// SidebarHideCLI hides workspaces created with the kaji command line.
	SidebarHideCLI = "cli"
	// SidebarHideOtherClient hides workspaces created from the mobile app or a browser.
	SidebarHideOtherClient = "other_client"
)

// treeKeyPrefix keys a parent workspace's collapsed children in ShellUIState.CollapsedSections.
const treeKeyPrefix = "tree:"

// WorkspaceTreeKey is the collapse key of a parent workspace's nested rows.
func WorkspaceTreeKey(workspaceID string) string { return treeKeyPrefix + workspaceID }

// provenanceFilter is the sidebar filter that hides workspaces of provenance p, "" when none does.
func provenanceFilter(p protocol.WorkspaceProvenance) string {
	switch p {
	case protocol.ProvenanceSchedule:
		return SidebarHideAutomation
	case protocol.ProvenanceCLI:
		return SidebarHideCLI
	case protocol.ProvenanceOtherClient:
		return SidebarHideOtherClient
	}
	return ""
}

// ProvenanceHidden reports whether the sidebar filter is on (tracked).
func (sh *ShellUIState) ProvenanceHidden(filter string) bool {
	return containsID(sh.HiddenProvenance.Get(), filter)
}

// HiddenWorkspaces tells which workspaces the provenance filters leave out of the list (tracked).
func (sh *ShellUIState) HiddenWorkspaces() func(protocol.Workspace) bool {
	hidden := sh.HiddenProvenance.Get()
	if len(hidden) == 0 {
		return func(protocol.Workspace) bool { return false }
	}
	prov := newProvenanceIndex(sh.app.Sessions.Get(), hidden)
	return prov.hiddenWorkspace
}

// ToggleProvenanceFilter turns a sidebar provenance filter on or off and remembers it across launches.
func (sh *ShellUIState) ToggleProvenanceFilter(filter string) {
	_ = sh.HiddenProvenance.Update(func(list []string) []string {
		next := make([]string, 0, len(list)+1)
		found := false
		for _, f := range list {
			if f == filter {
				found = true
				continue
			}
			next = append(next, f)
		}
		if !found {
			next = append(next, filter)
		}
		return next
	})
}

// workspaceHiddenByProvenance reports whether one of the hidden filters covers the workspace's provenance.
func workspaceHiddenByProvenance(w protocol.Workspace, sessions []protocol.SessionSnapshot, hidden []string) bool {
	if len(hidden) == 0 {
		return false
	}
	f := provenanceFilter(w.Provenance(sessions))
	return f != "" && containsID(hidden, f)
}

// emptyNestedMap is a shared read-only empty map returned by NestWorkspaces for flat sections so callers checking Depth != nil keep exact semantics with zero allocations.
var emptyNestedMap = map[string]int{}

// NestedUnder returns the workspaces that a folded parentID hides in its project's group: those nested under it at any depth. Pinned and archived ones have their rows elsewhere, and one that shown, when set, reports false for has none.
func NestedUnder(all []protocol.Workspace, parentID string, shown func(protocol.Workspace) bool) []protocol.Workspace {
	var out []protocol.Workspace
	under := map[string]bool{parentID: true}
	i := slices.IndexFunc(all, func(w protocol.Workspace) bool { return w.ID == parentID })
	if i < 0 {
		return nil
	}
	project := all[i].ProjectID
	for more := true; more; {
		more = false
		for _, w := range all {
			if under[w.ParentWorkspaceID] && !under[w.ID] && !w.Pinned && !w.Archived && w.ProjectID == project && (shown == nil || shown(w)) {
				under[w.ID], more = true, true
				out = append(out, w)
			}
		}
	}
	return out
}

// FoldedUnder is NestedUnder for the list as the user filters it by label, search and provenance (tracked).
func (sh *ShellUIState) FoldedUnder(parentID string) []protocol.Workspace {
	app := sh.app
	query, label, hidden := app.SidebarFilter.Get(), app.SelectedLabelID.Get(), sh.HiddenProvenance.Get()
	if query == "" && label == "" && len(hidden) == 0 {
		return NestedUnder(app.Workspaces.Get(), parentID, nil)
	}
	sessions := app.Sessions.Get()
	prov := newProvenanceIndex(sessions, hidden)
	projects := map[string]string{}
	if query != "" {
		for _, p := range app.Projects.Get() {
			projects[p.ID] = p.Name
		}
	}
	return NestedUnder(app.Workspaces.Get(), parentID, func(w protocol.Workspace) bool {
		return (label == "" || containsID(w.LabelIDs, label)) && !prov.hiddenWorkspace(w) && workspaceMatchesProjectQuery(w, query, projects[w.ProjectID], sessions)
	})
}

// NestWorkspaces orders list as a tree: each workspace follows its parent one level deeper, siblings keep their order in list, and a workspace whose parent is not in list stays at the top level. Rows under a parent that collapsed reports true for are left out. It returns the rows, each row's depth and each parent's number of nested workspaces in list.
func NestWorkspaces(list []protocol.Workspace, collapsed func(parentID string) bool) ([]protocol.Workspace, map[string]int, map[string]int) {
	if len(list) == 0 {
		return list, emptyNestedMap, emptyNestedMap
	}
	hasParent := false
	for i := range list {
		if list[i].ParentWorkspaceID != "" && list[i].ParentWorkspaceID != list[i].ID {
			hasParent = true
			break
		}
	}
	if !hasParent {
		return list, emptyNestedMap, emptyNestedMap
	}

	n := len(list)
	byID := make(map[string]int, n)
	for i := range list {
		byID[list[i].ID] = i
	}
	// Index children with flat int linked lists (firstChild, lastChild, nextChild) to avoid per-parent slice allocs and Workspace copies.
	var intBuf [256]int
	var ints []int
	need := 4 * n
	if need <= len(intBuf) {
		ints = intBuf[:need]
	} else {
		ints = make([]int, need)
	}
	firstChild := ints[0:n]
	lastChild := ints[n : 2*n]
	nextChild := ints[2*n : 3*n]
	childCount := ints[3*n : 4*n]
	for i := range firstChild {
		firstChild[i] = -1
		lastChild[i] = -1
		nextChild[i] = -1
		childCount[i] = 0
	}
	var rootBuf [64]int
	roots := rootBuf[:0]
	hasAnyChild := false
	for i := range list {
		pid := list[i].ParentWorkspaceID
		if pid != "" && pid != list[i].ID {
			if pIdx, ok := byID[pid]; ok {
				if prev := lastChild[pIdx]; prev >= 0 {
					nextChild[prev] = i
				} else {
					firstChild[pIdx] = i
				}
				lastChild[pIdx] = i
				childCount[pIdx]++
				hasAnyChild = true
				continue
			}
		}
		roots = append(roots, i)
	}
	if !hasAnyChild {
		return list, emptyNestedMap, emptyNestedMap
	}

	children := make(map[string]int)
	for i, c := range childCount {
		if c > 0 {
			children[list[i].ID] = c
		}
	}
	depth := make(map[string]int, n)
	out := make([]protocol.Workspace, 0, n)
	var placedBuf [64]bool
	var placed []bool
	if n <= len(placedBuf) {
		placed = placedBuf[:n]
	} else {
		placed = make([]bool, n)
	}
	var walk func(idx, d int)
	walk = func(idx, d int) {
		if placed[idx] {
			return
		}
		placed[idx] = true
		w := &list[idx]
		out = append(out, *w)
		depth[w.ID] = d
		if collapsed != nil && collapsed(w.ID) {
			return
		}
		for c := firstChild[idx]; c >= 0; c = nextChild[c] {
			walk(c, d+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	// A parent chain that loops has no root; show its members flat rather than lose them.
	for i := range list {
		if !placed[i] && !underCollapsedIdx(i, list, byID, collapsed) {
			walk(i, 0)
		}
	}
	return out, depth, children
}

// underCollapsedIdx reports whether one of list[idx]'s ancestors in byID is collapsed, so its absence from the tree is intended.
func underCollapsedIdx(idx int, list []protocol.Workspace, byID map[string]int, collapsed func(string) bool) bool {
	if collapsed == nil {
		return false
	}
	var seenBuf [8]int
	seen := seenBuf[:1]
	seen[0] = idx
	var seenMap map[int]struct{}
	for p := list[idx].ParentWorkspaceID; p != ""; {
		pIdx, ok := byID[p]
		if !ok {
			return false
		}
		if seenMap != nil {
			if _, dup := seenMap[pIdx]; dup {
				return false
			}
			seenMap[pIdx] = struct{}{}
		} else {
			for _, s := range seen {
				if s == pIdx {
					return false
				}
			}
			if len(seen) < len(seenBuf) {
				seen = append(seen, pIdx)
			} else {
				seenMap = make(map[int]struct{}, len(seen)+4)
				for _, s := range seen {
					seenMap[s] = struct{}{}
				}
				seenMap[pIdx] = struct{}{}
			}
		}
		if collapsed(p) {
			return true
		}
		p = list[pIdx].ParentWorkspaceID
	}
	return false
}

type descendantScratch struct {
	head  map[string]int
	tail  map[string]int
	next  []int
	seen  map[string]struct{}
	queue []string
}

var descendantScratchPool = sync.Pool{
	New: func() any {
		return &descendantScratch{
			head: make(map[string]int, 32),
			tail: make(map[string]int, 32),
			seen: make(map[string]struct{}, 32),
		}
	},
}

// WorkspaceDescendantIDs lists the active workspaces nested, at any depth, under the workspaces ids, leaving out ids themselves.
func WorkspaceDescendantIDs(all []protocol.Workspace, ids []string) []string {
	if len(ids) == 0 || len(all) == 0 {
		return nil
	}
	hasNested := false
	for i := range all {
		if !all[i].Archived && all[i].ParentWorkspaceID != "" {
			hasNested = true
			break
		}
	}
	if !hasNested {
		return nil
	}
	sc := descendantScratchPool.Get().(*descendantScratch)
	defer func() {
		clear(sc.head)
		clear(sc.tail)
		clear(sc.seen)
		clear(sc.queue)
		sc.queue = sc.queue[:0]
		descendantScratchPool.Put(sc)
	}()
	if cap(sc.next) < len(all) {
		sc.next = make([]int, len(all))
	} else {
		sc.next = sc.next[:len(all)]
	}
	head, tail, next := sc.head, sc.tail, sc.next
	for i := range all {
		w := &all[i]
		if w.Archived || w.ParentWorkspaceID == "" {
			continue
		}
		next[i] = -1
		if t, ok := tail[w.ParentWorkspaceID]; ok {
			next[t] = i
			tail[w.ParentWorkspaceID] = i
		} else {
			head[w.ParentWorkspaceID] = i
			tail[w.ParentWorkspaceID] = i
		}
	}
	seen := sc.seen
	queue := sc.queue[:0]
	for _, id := range ids {
		seen[id] = struct{}{}
		if _, hasKids := head[id]; hasKids {
			queue = append(queue, id)
		}
	}
	var out []string
	for qi := 0; qi < len(queue); qi++ {
		id := queue[qi]
		for ci, ok := head[id]; ok && ci >= 0; ci = next[ci] {
			k := all[ci].ID
			if _, visited := seen[k]; visited {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, k)
			if _, hasKids := head[k]; hasKids {
				queue = append(queue, k)
			}
		}
	}
	sc.queue = queue
	return out
}

// ActiveDescendants lists the active workspaces nested under the workspaces ids (tracked).
func (sh *ShellUIState) ActiveDescendants(ids []string) []string {
	return WorkspaceDescendantIDs(sh.app.Workspaces.Get(), ids)
}

// RequestArchiveWithDescendants archives the workspaces ids together with every active workspace nested under them, asking first as RequestArchiveWorkspaces does (Orca sleep with descendants).
func (sh *ShellUIState) RequestArchiveWithDescendants(ids []string) {
	all := append(append([]string(nil), ids...), WorkspaceDescendantIDs(sh.app.Workspaces.GetUntracked(), ids)...)
	sh.RequestArchiveWorkspaces(all)
}

// WorkspaceDetailsDraft is what the workspace details dialog showed when it opened (Opened*) and what it holds now; only the fields the user edited are saved, so a title or comment a session wrote while the dialog was open is not overwritten with the stale copy.
type WorkspaceDetailsDraft struct {
	OpenedTitle, OpenedComment string
	Title, Comment             string
}

// SaveWorkspaceDetails renames a workspace and replaces its status comment, sending only what the user edited, and closes the details dialog once both are saved.
func (s *AppState) SaveWorkspaceDetails(workspaceID string, d WorkspaceDetailsDraft) {
	cl := s.askedClient()
	title := strings.TrimSpace(d.Title)
	comment := strings.TrimSpace(d.Comment)
	if cl == nil || workspaceID == "" {
		return
	}
	rename := title != "" && title != strings.TrimSpace(d.OpenedTitle)
	recomment := comment != strings.TrimSpace(d.OpenedComment)
	if !rename && !recomment {
		s.RenameWorkspaceID.Set("")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var saved []protocol.Workspace
		var err error
		if rename {
			var ws protocol.Workspace
			if ws, err = cl.RenameWorkspace(ctx, workspaceID, title); err == nil {
				saved = append(saved, ws)
			}
		}
		if err == nil && recomment {
			var ws protocol.Workspace
			if ws, err = cl.SetWorkspaceStatus(ctx, protocol.WorkspaceStatusRequest{WorkspaceID: workspaceID, Comment: &comment}); err == nil {
				saved = append(saved, ws)
			}
		}
		s.Scope.Post(func() {
			for _, ws := range saved {
				s.upsertWorkspace(ws)
			}
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			// The dialog may show the next workspace by then.
			if s.RenameWorkspaceID.GetUntracked() == workspaceID {
				s.RenameWorkspaceID.Set("")
			}
		})
	}()
}

// WorkspaceProvenanceText says where a workspace came from, naming the session that created it while that session is still known.
func WorkspaceProvenanceText(cx *core.Scope, w protocol.Workspace, sessions []protocol.SessionSnapshot) string {
	switch w.Provenance(sessions) {
	case protocol.ProvenanceCLI:
		return locales.WorkspaceCreatedByCLI(cx)
	case protocol.ProvenanceMCPSession:
		for _, a := range sessions {
			if w.CreatorSessionID != "" && a.ID == w.CreatorSessionID && a.Title != "" {
				return locales.WorkspaceCreatedByNamedSession(cx, a.Title)
			}
		}
		return locales.WorkspaceCreatedBySession(cx)
	case protocol.ProvenanceOtherClient:
		return locales.WorkspaceCreatedByOtherClient(cx)
	case protocol.ProvenanceSchedule:
		return locales.WorkspaceCreatedBySchedule(cx)
	case protocol.ProvenanceArena:
		return locales.WorkspaceCreatedByArena(cx)
	}
	return locales.WorkspaceCreatedByUser(cx)
}
