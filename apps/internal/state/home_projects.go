package state

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type HomeProject struct {
	Project       protocol.Project
	Pinned, Draft bool
	Branch, Owner string
	Latest        time.Time
	Checkout      *protocol.CheckoutStatus
	// Host names the computer it is on when that is not the active one (ProjectsElsewhere), whose ID is then part of the project's.
	Host string
}

type homeProjectsScratch struct {
	latest map[string]time.Time
	bases  map[string]int
}

var homeProjectsScratchPool = sync.Pool{
	New: func() any {
		return &homeProjectsScratch{
			latest: make(map[string]time.Time, 64),
			bases:  make(map[string]int, 64),
		}
	},
}

// ProjectChoices ranks projects by activity, but only reports changes from
// the project's own checkout. A task's worktree can be on another branch.
func (h *HomeState) ProjectChoices(query string) []HomeProject {
	host, b := h.app.ActiveHostID.Get(), h.dispatches.Get()
	workspaces := h.app.Workspaces.Get()
	projects := h.app.Projects.Get()
	if len(projects) == 0 {
		return nil
	}
	sc := homeProjectsScratchPool.Get().(*homeProjectsScratch)
	defer func() {
		if len(sc.latest) > 0 {
			clear(sc.latest)
		}
		if len(sc.bases) > 0 {
			clear(sc.bases)
		}
		homeProjectsScratchPool.Put(sc)
	}()
	latest := sc.latest
	bases := sc.bases
	for i := range workspaces {
		w := &workspaces[i]
		if w.Archived {
			continue
		}
		if w.UpdatedAt.After(latest[w.ProjectID]) {
			latest[w.ProjectID] = w.UpdatedAt
		}
		if w.Kind != protocol.WorkspaceKindWorktree && w.ArenaGroupID == "" {
			clean := filepath.Clean(w.Cwd)
			if oldIdx, ok := bases[clean]; !ok || w.UpdatedAt.After(workspaces[oldIdx].UpdatedAt) {
				bases[clean] = i
			}
		}
	}
	hasDispatch := len(b.Pinned) > 0 || len(b.Drafts) > 0 || len(b.Attachments) > 0 || len(b.Branches) > 0
	matcher := NewSearchMatcher(query)
	hasQuery := !matcher.Empty()
	list := make([]HomeProject, 0, len(projects))
	for i := range projects {
		p := &projects[i]
		var pinned, draft bool
		branch := p.DefaultBranch
		if hasDispatch {
			key := homeKey(host, p)
			pinned = b.Pinned[key]
			draft = b.Drafts[key] != "" || len(b.Attachments[key]) > 0
			if br := b.Branches[key]; br != "" {
				branch = br
			}
		}
		repo, _ := ParseRepoRef(p.RemoteURL)
		if hasQuery && !matcher.Matches4(p.Name, p.Path, branch, repo) {
			continue
		}
		var checkout *protocol.CheckoutStatus
		if len(bases) > 0 {
			if idx, ok := bases[filepath.Clean(p.Path)]; ok {
				checkout = workspaces[idx].CheckoutStatus
			}
		}
		owner, _, _ := strings.Cut(repo, "/")
		list = append(list, HomeProject{
			Project:  *p,
			Pinned:   pinned,
			Draft:    draft,
			Branch:   branch,
			Owner:    owner,
			Latest:   latest[p.ID],
			Checkout: checkout,
		})
	}
	if len(list) > 1 {
		type projectSortKey struct {
			idx    int
			pinned bool
			sec    int64
			nsec   int32
		}
		var stackBuf [128]projectSortKey
		var keys []projectSortKey
		if len(list) <= len(stackBuf) {
			keys = stackBuf[:len(list)]
		} else {
			keys = make([]projectSortKey, len(list))
		}
		for i := range list {
			t := list[i].Latest
			keys[i] = projectSortKey{idx: i, pinned: list[i].Pinned, sec: t.Unix(), nsec: int32(t.Nanosecond())}
		}
		slices.SortStableFunc(keys, func(a, b projectSortKey) int {
			if a.pinned != b.pinned {
				if a.pinned {
					return -1
				}
				return 1
			}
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
			la, lb := &list[a.idx].Project, &list[b.idx].Project
			if c := strings.Compare(la.Name, lb.Name); c != 0 {
				return c
			}
			return strings.Compare(la.Path, lb.Path)
		})
		for i := range keys {
			if keys[i].idx < 0 || keys[i].idx == i {
				keys[i].idx = -1
				continue
			}
			tmp := list[i]
			dst := i
			for {
				src := keys[dst].idx
				keys[dst].idx = -1
				if src == i {
					list[dst] = tmp
					break
				}
				list[dst] = list[src]
				dst = src
			}
		}
	}
	return list
}

func (h *HomeState) ToggleProjectPin(p protocol.Project) {
	key := homeKey(h.app.ActiveHostID.GetUntracked(), &p)
	b := h.dispatches.GetUntracked().copy()
	if b.Pinned[key] {
		delete(b.Pinned, key)
	} else {
		b.Pinned[key] = true
	}
	h.save(b)
}

func (h *HomeState) BaseBranch() string {
	p := h.Project()
	if p == nil || !p.IsGitRepo {
		return ""
	}
	return cmp.Or(h.dispatches.Get().Branches[homeKey(h.app.ActiveHostID.Get(), p)], p.DefaultBranch)
}

func (h *HomeState) SetBaseBranch(branch string) {
	p := core.Untracked(h.app.Scope, h.Project)
	if p == nil || !p.IsGitRepo {
		return
	}
	host := h.app.ActiveHostID.GetUntracked()
	key := homeKey(host, p)
	b := h.dispatches.GetUntracked().copy()
	b.Selected[host] = p.ID
	if branch == "" {
		delete(b.Branches, key)
	} else {
		b.Branches[key] = branch
	}
	if h.save(b) {
		h.project.Set(p.ID)
		h.interaction++
	}
}

// LoadBranches requests the selected checkout, independent of the last open workspace.
func (h *HomeState) LoadBranches(cx *core.Scope, done func([]string, error)) {
	s := h.app
	p, cl := core.Untracked(s.Scope, h.Project), s.Client()
	if p == nil || cl == nil {
		done(nil, errors.New(locales.DaemonNotConnected(s.Scope)))
		return
	}
	call := s.callFor(s.ActiveHostID.GetUntracked(), p.ID)
	left, cancel := context.WithCancel(context.Background())
	cx.Cleanup(cancel)
	go func() {
		defer cancel()
		var branches []string
		err := call(12*time.Second, func(ctx context.Context, cl *client.Client) error {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(left, cancel)()
			var err error
			branches, err = cl.CheckoutBranches(ctx, p.Path)
			return err
		})
		cx.Post(func() {
			if cl != s.Client() {
				done(nil, errors.New(locales.DaemonNotConnected(cx)))
				return
			}
			done(branches, err)
		})
	}()
}

// OpenProjectPane targets the checkout selected in the dispatch bar, even
// when the last workspace was a different worktree.
func (h *HomeState) OpenProjectPane(pane PaneKind) {
	s := h.app
	p := core.Untracked(s.Scope, h.Project)
	if p == nil || s.Client() == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	if id := projectBaseWorkspace(s.Workspaces.GetUntracked(), p.Path); id != "" {
		s.OpenWorkspacePane(id, pane)
		return
	}
	req := protocol.CreateWorkspaceRequest{ProjectID: p.ID, Cwd: p.Path}
	if pane == PaneTerminal {
		s.CreateWorkspaceWithTerminal(req, "", nil)
		return
	}
	s.CreateWorkspaceInPane(req, pane, nil)
}

type projectLayout struct {
	Grouped bool
	Order   []string
}

type HomeProjectGroup struct {
	Key, Owner string
	Items      []HomeProject
}

func (h *HomeState) GroupByOwner() bool {
	return h.dispatches.Get().Layouts[h.app.ActiveHostID.Get()].Grouped
}

func (h *HomeState) ToggleOwnerGroups() {
	host := h.app.ActiveHostID.GetUntracked()
	b := h.dispatches.GetUntracked().copy()
	layout := b.Layouts[host]
	layout.Grouped = !layout.Grouped
	b.Layouts[host] = layout
	h.save(b)
}

// ProjectGroups keeps pins separate. Search stays flat so Return always
// selects the first visible result, regardless of the saved group order.
func (h *HomeState) ProjectGroups(query string) []HomeProjectGroup {
	layout := h.dispatches.Get().Layouts[h.app.ActiveHostID.Get()]
	grouped := layout.Grouped && strings.TrimSpace(query) == ""
	choices := h.ProjectChoices(query)
	if len(choices) == 0 {
		return nil
	}
	// ProjectChoices places all pinned entries first in a contiguous prefix.
	nPinned := 0
	for nPinned < len(choices) && choices[nPinned].Pinned {
		nPinned++
	}
	if !grouped {
		groups := make([]HomeProjectGroup, 0, 2)
		if nPinned > 0 {
			groups = append(groups, HomeProjectGroup{Key: "pinned", Items: choices[:nPinned:nPinned]})
		}
		if nPinned < len(choices) {
			groups = append(groups, HomeProjectGroup{Key: "all", Items: choices[nPinned:len(choices):len(choices)]})
		}
		return groups
	}

	rest := choices[nPinned:]
	ownerIdx := make(map[string]int, min(len(rest), 32))
	var owners []string
	var counts []int
	var slotBuf [128]int
	var slots []int
	if len(rest) <= len(slotBuf) {
		slots = slotBuf[:len(rest)]
	} else {
		slots = make([]int, len(rest))
	}
	for i := range rest {
		owner := rest[i].Owner
		idx, ok := ownerIdx[owner]
		if !ok {
			idx = len(owners)
			ownerIdx[owner] = idx
			owners = append(owners, owner)
			counts = append(counts, 0)
		}
		slots[i] = idx
		counts[idx]++
	}
	totalGroups := len(owners)
	if nPinned > 0 {
		totalGroups++
	}
	groups := make([]HomeProjectGroup, 0, totalGroups)
	if nPinned > 0 {
		groups = append(groups, HomeProjectGroup{Key: "pinned", Items: choices[:nPinned:nPinned]})
	}
	if len(rest) > 0 {
		slab := make([]HomeProject, len(rest))
		off := 0
		base := len(groups)
		for i, owner := range owners {
			c := counts[i]
			groups = append(groups, HomeProjectGroup{
				Key:   "owner-" + owner,
				Owner: owner,
				Items: slab[off : off : off+c],
			})
			off += c
		}
		for i := range rest {
			g := &groups[base+slots[i]]
			g.Items = append(g.Items, rest[i])
		}
	}
	if len(groups) > 1 {
		var ranks map[string]int
		if len(layout.Order) > 0 {
			ranks = make(map[string]int, len(layout.Order))
			for i, owner := range layout.Order {
				ranks[owner] = i + 1
			}
		}
		type groupOrder struct {
			idx  int
			rank int
		}
		var orderBuf [64]groupOrder
		var order []groupOrder
		if len(groups) <= len(orderBuf) {
			order = orderBuf[:len(groups)]
		} else {
			order = make([]groupOrder, len(groups))
		}
		defaultRank := len(layout.Order) + 1
		emptyRank := len(layout.Order) + 2
		for i := range groups {
			g := &groups[i]
			r := defaultRank
			if g.Key == "pinned" {
				r = 0
			} else if ranks != nil && ranks[g.Owner] != 0 {
				r = ranks[g.Owner]
			} else if g.Owner == "" {
				r = emptyRank
			}
			order[i] = groupOrder{idx: i, rank: r}
		}
		slices.SortStableFunc(order, func(a, b groupOrder) int {
			if a.rank != b.rank {
				return cmp.Compare(a.rank, b.rank)
			}
			return strings.Compare(groups[a.idx].Owner, groups[b.idx].Owner)
		})
		sorted := make([]HomeProjectGroup, len(groups))
		for i, o := range order {
			sorted[i] = groups[o.idx]
		}
		groups = sorted
	}
	return groups
}

func (h *HomeState) MoveOwner(owner string, delta int) {
	var order []string
	for _, g := range h.ProjectGroups("") {
		if strings.HasPrefix(g.Key, "owner-") {
			order = append(order, g.Owner)
		}
	}
	i := slices.Index(order, owner)
	if i < 0 || i+delta < 0 || i+delta >= len(order) {
		return
	}
	order[i], order[i+delta] = order[i+delta], order[i]
	host := h.app.ActiveHostID.GetUntracked()
	b := h.dispatches.GetUntracked().copy()
	b.Layouts[host] = projectLayout{Grouped: true, Order: order}
	h.save(b)
}
