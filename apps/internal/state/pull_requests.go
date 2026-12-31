package state

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The Pull Requests page of Kaji Desktop: the open change requests of every project of the active host in one list, read from their forges through the daemon.

const (
	// PullsPageAge and PullsBadgeAge are how old the list may become while the page shows it, and while only the sidebar counts it: each reading asks every repository's forge.
	PullsPageAge  = 5 * time.Minute
	PullsBadgeAge = 15 * time.Minute
	// pullsAtOnce is how many repositories are read at the same time.
	pullsAtOnce = 4
	// pullsPerRepository is how many the daemon lists of one repository.
	pullsPerRepository = 30
	// pullsAgain is how long GitHub gets to work out whether a change request merges, which it does only once somebody asked.
	pullsAgain = 5 * time.Second
	// PullStaleAfter is how long nothing has to happen to a change request for it to count as stale.
	PullStaleAfter = 7 * 24 * time.Hour
)

// PullFilter is one of the views of the list.
type PullFilter string

const (
	PullsAll       PullFilter = "all"
	PullsMergeable PullFilter = "mergeable"
	PullsConflict  PullFilter = "conflict"
	PullsStale     PullFilter = "stale"
)

// PullFilters are the views in the order they are shown.
var PullFilters = []PullFilter{PullsAll, PullsMergeable, PullsConflict, PullsStale}

// PullBlock is why a change request cannot be merged now; empty when it can.
type PullBlock string

const (
	PullBlockNone     PullBlock = ""
	PullBlockClosed   PullBlock = "closed"
	PullBlockDraft    PullBlock = "draft"
	PullBlockConflict PullBlock = "conflict"
	PullBlockChanges  PullBlock = "changes"
	PullBlockReview   PullBlock = "review"
	PullBlockChecks   PullBlock = "checks"
	PullBlockBehind   PullBlock = "behind"
	// PullBlockForge is a rule of the forge that it does not name, such as a required check that has not passed yet.
	PullBlockForge PullBlock = "forge"
	// PullBlockUnknown is a forge that has not worked out yet whether it merges.
	PullBlockUnknown PullBlock = "unknown"
)

// PullRequest is one row of the list: a change request and the checkout its forge is asked through.
type PullRequest struct {
	ProjectID string
	Cwd       string
	// Repository is the owner/name path that owns the number, or the project's name where the forge does not say.
	Repository string
	Info       protocol.PullRequestInfo
	// Opened is set for one that Open read, which the list of the open ones does not have.
	Opened bool
}

// Key identifies the change request on the active host.
func (p PullRequest) Key() string {
	return p.keyPtr()
}

func (p *PullRequest) keyPtr() string {
	if p.Info.URL != "" {
		return p.Info.URL
	}
	return p.Cwd + "#" + strconv.Itoa(p.Info.Number)
}

// ShortRepository is the repository's name without its owner.
func (p PullRequest) ShortRepository() string {
	return p.Repository[strings.LastIndexByte(p.Repository, '/')+1:]
}

// Block is why the change request cannot be merged now. Checks that still run do not hold it back unless the forge says so.
func (p PullRequest) Block() PullBlock {
	return p.blockPtr()
}

func (p *PullRequest) blockPtr() PullBlock {
	pr := &p.Info
	open := pr.State == "open" || pr.State == "draft"
	if pr.Number == 0 || !open {
		return PullBlockClosed
	}
	if p.conflictsPtr() {
		return PullBlockConflict
	}
	s := pr.MergeStateStatus
	if pr.Draft || pr.State == "draft" || strings.EqualFold(s, "DRAFT") || strings.EqualFold(s, "DRAFT_STATUS") {
		return PullBlockDraft
	}
	if pr.ReviewDecision == "changes_requested" || strings.EqualFold(s, "REQUESTED_CHANGES") {
		return PullBlockChanges
	}
	if pr.ReviewDecision == "review_required" || strings.EqualFold(s, "NOT_APPROVED") {
		return PullBlockReview
	}
	for i := range pr.Checks {
		switch pr.Checks[i].Conclusion {
		case "failure", "cancelled", "timed_out", "action_required", "startup_failure":
			return PullBlockChecks
		}
	}
	if strings.EqualFold(s, "BEHIND") || strings.EqualFold(s, "NEED_REBASE") {
		return PullBlockBehind
	}
	switch len(s) {
	case 0:
		if pr.Mergeable != nil {
			return PullBlockNone // Gitea says no more than this
		}
		return PullBlockUnknown
	case 5:
		if strings.EqualFold(s, "CLEAN") {
			return PullBlockNone
		}
	case 7:
		if strings.EqualFold(s, "UNKNOWN") {
			return PullBlockUnknown
		}
	case 8:
		if strings.EqualFold(s, "UNSTABLE") {
			return PullBlockNone
		}
		if strings.EqualFold(s, "CHECKING") {
			return PullBlockUnknown
		}
	case 9:
		if strings.EqualFold(s, "HAS_HOOKS") || strings.EqualFold(s, "MERGEABLE") {
			return PullBlockNone
		}
		if strings.EqualFold(s, "UNCHECKED") || strings.EqualFold(s, "PREPARING") {
			return PullBlockUnknown
		}
	case 13:
		if strings.EqualFold(s, "CAN_BE_MERGED") {
			return PullBlockNone
		}
	}
	return PullBlockForge
}

// Conflicts reports a head that does not merge into its base.
func (p PullRequest) Conflicts() bool {
	return p.conflictsPtr()
}

func (p *PullRequest) conflictsPtr() bool {
	s := p.Info.MergeStateStatus
	switch len(s) {
	case 0:
		return p.Info.Mergeable != nil && !*p.Info.Mergeable
	case 5:
		if strings.EqualFold(s, "DIRTY") {
			return true
		}
		if strings.EqualFold(s, "CLEAN") {
			return p.Info.Mergeable != nil && !*p.Info.Mergeable
		}
	case 6:
		if strings.EqualFold(s, "BEHIND") {
			return p.Info.Mergeable != nil && !*p.Info.Mergeable
		}
	case 7:
		if strings.EqualFold(s, "UNKNOWN") || strings.EqualFold(s, "BLOCKED") {
			return p.Info.Mergeable != nil && !*p.Info.Mergeable
		}
	case 8:
		if strings.EqualFold(s, "CONFLICT") {
			return true
		}
		if strings.EqualFold(s, "UNSTABLE") {
			return p.Info.Mergeable != nil && !*p.Info.Mergeable
		}
	case 9:
		if strings.EqualFold(s, "HAS_HOOKS") {
			return p.Info.Mergeable != nil && !*p.Info.Mergeable
		}
	case 16:
		if strings.EqualFold(s, "CANNOT_BE_MERGED") {
			return true
		}
	}
	return false
}

// Stale reports that nothing happened to it for PullStaleAfter.
func (p PullRequest) Stale(now time.Time) bool {
	return p.stalePtr(now)
}

func (p *PullRequest) stalePtr(now time.Time) bool {
	return !p.Info.UpdatedAt.IsZero() && now.Sub(p.Info.UpdatedAt) >= PullStaleAfter
}

// In reports whether filter shows it.
func (p PullRequest) In(filter PullFilter, now time.Time) bool {
	return p.inPtr(filter, now)
}

func (p *PullRequest) inPtr(filter PullFilter, now time.Time) bool {
	switch filter {
	case PullsMergeable:
		return p.blockPtr() == PullBlockNone
	case PullsConflict:
		return p.conflictsPtr()
	case PullsStale:
		return p.stalePtr(now)
	}
	return true
}

func (p PullRequest) matches(query string) bool {
	if ref, ok := protocol.ParseChangeRequestURL(query); ok {
		own, _ := protocol.ParseChangeRequestURL(p.Info.URL)
		return own.URL == ref.URL
	}
	m := NewSearchMatcher(query)
	return p.matchesMatcher(&m)
}

func (p *PullRequest) matchesMatcher(m *SearchMatcher) bool {
	if m.Empty() {
		return true
	}
	st := m.newState()
	if st.feed(p.Info.Title) || st.feed(p.Repository) || st.feed(p.Info.Author) || st.feed(p.Info.HeadBranch) {
		return true
	}
	var numBuf [24]byte
	numBuf[0] = '#'
	return st.feed(string(strconv.AppendInt(numBuf[:1], int64(p.Info.Number), 10)))
}

// PullDetail is what is read of the selected change request beyond its row.
type PullDetail struct {
	Key      string
	Loading  bool
	Err      string
	Timeline *protocol.PRTimeline
}

// Verdicts counts the reviews that approved or asked for changes, and LatestReview is the newest review with a text.
func (d PullDetail) Verdicts() int {
	n := 0
	for _, it := range d.items() {
		if it.Kind == "review" && (it.ReviewState == "approved" || it.ReviewState == "changes_requested") {
			n++
		}
	}
	return n
}

func (d PullDetail) LatestReview() (protocol.PRTimelineItem, bool) {
	for _, it := range slices.Backward(d.items()) {
		if it.Kind == "review" && strings.TrimSpace(it.Body) != "" {
			return it, true
		}
	}
	return protocol.PRTimelineItem{}, false
}

func (d PullDetail) items() []protocol.PRTimelineItem {
	if d.Timeline == nil {
		return nil
	}
	return d.Timeline.Items
}

// PullFailure is a repository whose change requests could not be read.
type PullFailure struct{ Project, Message string }

// PullsState is the Pull Requests page. Fields without signals belong to the UI goroutine.
type PullsState struct {
	Items    *core.Signal[[]PullRequest]
	Failures *core.Signal[[]PullFailure]
	Loading  *core.Signal[bool]
	// Loaded is set once the active host's list has been read.
	Loaded *core.Signal[bool]
	// Capped is set while a repository has as many as the daemon lists of one.
	Capped *core.Signal[bool]

	Filter     *core.Signal[PullFilter]
	Repository *core.Signal[string]
	Query      *core.Signal[string]
	// Selected is the Key of the change request on the right.
	Selected *core.Signal[string]
	Detail   *core.Signal[PullDetail]
	// Acting is the Key of the change request that a merge or a review is on its way for.
	Acting *core.Signal[string]
	// Opening is the Key of the PullTarget that is being read.
	Opening *core.Signal[string]

	app      *AppState
	loadedAt time.Time
	// asked are the repositories of the last reading.
	asked   []pullSource
	seq     int
	detail  int
	opening int
	retried bool
}

func newPullsState(cx *core.Scope, app *AppState) *PullsState {
	p := &PullsState{
		Items:      core.NewSignalFunc(cx, []PullRequest(nil), nil),
		Failures:   core.NewSignalFunc(cx, []PullFailure(nil), slices.Equal),
		Loading:    core.NewSignal(cx, false),
		Loaded:     core.NewSignal(cx, false),
		Capped:     core.NewSignal(cx, false),
		Filter:     core.NewSignal(cx, PullsAll),
		Repository: core.NewSignal(cx, ""),
		Query:      core.NewSignal(cx, ""),
		Selected:   core.NewSignal(cx, ""),
		Detail:     core.NewSignalFunc(cx, PullDetail{}, nil),
		Acting:     core.NewSignal(cx, ""),
		Opening:    core.NewSignal(cx, ""),
		app:        app,
	}
	host := app.ActiveHostID.GetUntracked()
	cx.Effect(func() {
		id := app.ActiveHostID.Get()
		cx.Untrack(func() {
			if id != host {
				host = id
				p.reset()
			}
		})
	})
	return p
}

// reset forgets another host's change requests, and what is still being read of them.
func (p *PullsState) reset() {
	p.seq++
	p.detail++
	p.opening++
	p.loadedAt = time.Time{}
	p.Items.Set(nil)
	p.Failures.Set(nil)
	p.Loading.Set(false)
	p.Loaded.Set(false)
	p.Capped.Set(false)
	p.Repository.Set("")
	p.Selected.Set("")
	p.Detail.Set(PullDetail{})
	p.Acting.Set("")
	p.Opening.Set("")
}

// Follow keeps the list no older than age while cx shows something of it: it reads the list once the host is connected, when its projects change, and again whenever it has become too old.
func (p *PullsState) Follow(cx *core.Scope, age time.Duration) {
	fresh := func() {
		if p.app.ConnStatus.GetUntracked() == "connected" {
			p.EnsureFresh(age)
		}
	}
	sources := core.NewMemoFunc(cx, func() []pullSource { return pullSources(p.app.Projects.Get()) }, slices.Equal)
	cx.Effect(func() {
		p.app.ConnStatus.Get()
		p.app.ActiveHostID.Get()
		sources.Get()
		cx.Untrack(fresh)
	})
	var arm func()
	arm = func() { cx.AfterFunc(age, func() { fresh(); arm() }) }
	arm()
}

// EnsureFresh reads the list unless the same repositories are being read or were read within age.
func (p *PullsState) EnsureFresh(age time.Duration) {
	if !p.loadedAt.IsZero() && slices.Equal(p.asked, pullSources(p.app.Projects.GetUntracked())) && (p.Loading.GetUntracked() || p.app.Scope.Now().Sub(p.loadedAt) < age) {
		return
	}
	p.Refresh()
}

// Refresh reads the open change requests of every repository of the active host.
func (p *PullsState) Refresh() {
	p.retried = false
	p.load()
}

type pullSource struct{ id, name, path, remote string }

// pullSources are the projects to ask, each repository once: several projects can be checkouts of the same one.
func pullSources(projects []protocol.Project) []pullSource {
	seen := map[string]bool{}
	var out []pullSource
	for _, pr := range projects {
		if !pr.IsGitRepo {
			continue
		}
		remote := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(pr.RemoteURL), "/"), ".git"))
		if remote != "" && seen[remote] {
			continue
		}
		seen[remote] = true
		out = append(out, pullSource{pr.ID, pr.Name, pr.Path, remote})
	}
	return out
}

func (p *PullsState) load() {
	cl := p.app.Client()
	if cl == nil {
		return
	}
	p.seq++
	seq := p.seq
	sources := pullSources(p.app.Projects.GetUntracked())
	p.loadedAt, p.asked = p.app.Scope.Now(), sources
	p.Loading.Set(true)
	go func() {
		lists, errs := make([][]protocol.PullRequestInfo, len(sources)), make([]error, len(sources))
		turn := make(chan struct{}, pullsAtOnce)
		var wg sync.WaitGroup
		for i, src := range sources {
			wg.Go(func() {
				turn <- struct{}{}
				defer func() { <-turn }()
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				defer cancel()
				lists[i], errs[i] = cl.ListGitHubPRs(ctx, src.path, "open")
			})
		}
		wg.Wait()
		p.app.Scope.Post(func() {
			if p.seq == seq {
				p.apply(sources, lists, errs)
			}
		})
	}()
}

func (p *PullsState) apply(sources []pullSource, lists [][]protocol.PullRequestInfo, errs []error) {
	was := p.Items.GetUntracked()
	var items []PullRequest
	var failures []PullFailure
	seen := map[string]bool{}
	capped, unknown := false, false
	for i, src := range sources {
		if errs[i] != nil {
			// A repository without a remote has no forge to ask, which is no failure. What was known of one that does not answer stays.
			if src.remote != "" {
				failures = append(failures, PullFailure{src.name, p.app.UserError(errs[i])})
				for _, it := range was {
					if it.ProjectID == src.id && !seen[it.Key()] {
						seen[it.Key()] = true
						items = append(items, it)
					}
				}
			}
			continue
		}
		capped = capped || len(lists[i]) >= pullsPerRepository
		for _, pr := range lists[i] {
			it := newPullRequest(src, pr)
			if seen[it.Key()] {
				continue
			}
			seen[it.Key()] = true
			unknown = unknown || it.Block() == PullBlockUnknown
			items = append(items, it)
		}
	}
	for _, it := range was {
		if it.Opened && !seen[it.Key()] {
			seen[it.Key()] = true
			items = append(items, it)
		}
	}
	sortPulls(items)
	if len(failures) > 0 && len(failures) == len(sources) {
		p.loadedAt = time.Time{} // most likely the connection, so the next occasion tries again
	}
	p.app.Scope.Batch(func() {
		p.Items.Set(items)
		p.Failures.Set(failures)
		p.Capped.Set(capped)
		p.Loading.Set(false)
		p.Loaded.Set(true)
	})
	if repo := p.Repository.GetUntracked(); repo != "" && !slices.Contains(p.repositories(items), repo) {
		p.Repository.Set("")
	}
	if key := p.Selected.GetUntracked(); key != "" && !seen[key] {
		p.Selected.Set("")
		p.Detail.Set(PullDetail{})
	}
	if unknown && !p.retried {
		p.retried = true
		seq := p.seq
		p.app.Scope.AfterFunc(pullsAgain, func() {
			if p.seq == seq {
				p.load()
			}
		})
	}
}

type pullSortKey struct {
	idx  int
	sec  int64
	nsec int32
}

var pullSortPool = sync.Pool{
	New: func() any {
		s := make([]pullSortKey, 0, 128)
		return &s
	},
}

// sortPulls puts the one that changed last first.
func sortPulls(items []PullRequest) {
	if len(items) <= 1 {
		return
	}
	keyPtr := pullSortPool.Get().(*[]pullSortKey)
	keys := (*keyPtr)[:0]
	if cap(keys) < len(items) {
		keys = make([]pullSortKey, len(items))
	} else {
		keys = keys[:len(items)]
	}
	defer func() {
		*keyPtr = keys[:0]
		pullSortPool.Put(keyPtr)
	}()
	for i := range items {
		t := items[i].Info.UpdatedAt
		keys[i] = pullSortKey{idx: i, sec: t.Unix(), nsec: int32(t.Nanosecond())}
	}
	slices.SortFunc(keys, func(a, b pullSortKey) int {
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
		return cmp.Compare(a.idx, b.idx)
	})
	// Permute items in-place in O(N) moves with zero slice allocations.
	for i := range keys {
		if keys[i].idx == i || keys[i].idx < 0 {
			continue
		}
		tmp := items[i]
		cur := i
		for {
			src := keys[cur].idx
			keys[cur].idx = -1
			if src == i {
				items[cur] = tmp
				break
			}
			items[cur] = items[src]
			cur = src
		}
	}
}

func newPullRequest(src pullSource, pr protocol.PullRequestInfo) PullRequest {
	repo := pr.ProjectPath
	if ref, ok := protocol.ParseChangeRequestURL(pr.URL); ok && repo == "" {
		repo = ref.ProjectPath
	}
	return PullRequest{ProjectID: src.id, Cwd: src.path, Repository: cmp.Or(repo, src.name), Info: pr}
}

func (p *PullsState) repositories(items []PullRequest) []string {
	if len(items) == 0 {
		return nil
	}
	var out []string
	if len(items) > 8 {
		seen := make(map[string]struct{}, min(len(items), 32))
		for i := range items {
			r := items[i].Repository
			if _, ok := seen[r]; !ok {
				seen[r] = struct{}{}
				out = append(out, r)
			}
		}
	} else {
		for i := range items {
			if !slices.Contains(out, items[i].Repository) {
				out = append(out, items[i].Repository)
			}
		}
	}
	slices.Sort(out)
	return out
}

// Repositories are the repositories with open change requests, by name (tracked).
func (p *PullsState) Repositories() []string { return p.repositories(p.Items.Get()) }

// PullCounts holds the open change request counts for every filter view.
type PullCounts struct {
	All       int
	Mergeable int
	Conflict  int
	Stale     int
}

// For returns the count for filter f.
func (c PullCounts) For(f PullFilter) int {
	switch f {
	case PullsMergeable:
		return c.Mergeable
	case PullsConflict:
		return c.Conflict
	case PullsStale:
		return c.Stale
	}
	return c.All
}

// Counts computes all four filter counts in a single pass over the open change requests (tracked).
func (p *PullsState) Counts() PullCounts {
	now := p.app.Scope.Now()
	items := p.Items.Get()
	var c PullCounts
	for i := range items {
		it := &items[i]
		if it.Opened {
			continue
		}
		c.All++
		switch it.blockPtr() {
		case PullBlockNone:
			c.Mergeable++
		case PullBlockConflict:
			c.Conflict++
		case PullBlockClosed:
			if it.conflictsPtr() {
				c.Conflict++
			}
		}
		if it.stalePtr(now) {
			c.Stale++
		}
	}
	return c
}

// Count is how many of the open change requests filter shows, without those that Open added (tracked).
func (p *PullsState) Count(filter PullFilter) int {
	now, n := p.app.Scope.Now(), 0
	items := p.Items.Get()
	for i := range items {
		if !items[i].Opened && items[i].inPtr(filter, now) {
			n++
		}
	}
	return n
}

// Shown are the rows the filters leave (tracked).
func (p *PullsState) Shown() []PullRequest {
	filter, repo, query, now := p.Filter.Get(), p.Repository.Get(), p.Query.Get(), p.app.Scope.Now()
	items := p.Items.Get()
	if len(items) == 0 {
		return nil
	}
	var (
		isURL   bool
		refURL  string
		matcher SearchMatcher
	)
	if query != "" {
		if ref, ok := protocol.ParseChangeRequestURL(query); ok {
			isURL = true
			refURL = ref.URL
		} else {
			matcher = NewSearchMatcher(query)
		}
	}
	var out []PullRequest
	if filter == PullsAll && repo == "" && query == "" {
		out = make([]PullRequest, 0, len(items))
	}
	for i := range items {
		it := &items[i]
		if !it.inPtr(filter, now) || (repo != "" && it.Repository != repo) {
			continue
		}
		if isURL {
			own, _ := protocol.ParseChangeRequestURL(it.Info.URL)
			if own.URL != refURL {
				continue
			}
		} else if !it.matchesMatcher(&matcher) {
			continue
		}
		out = append(out, *it)
	}
	return out
}

// Current is the selected change request (tracked).
func (p *PullsState) Current() (PullRequest, bool) { return find(p.Items.Get(), p.Selected.Get()) }

func find(items []PullRequest, key string) (PullRequest, bool) {
	if key == "" {
		return PullRequest{}, false
	}
	for i := range items {
		if items[i].keyPtr() == key {
			return items[i], true
		}
	}
	return PullRequest{}, false
}

// Select shows the change request key on the right and reads it anew.
func (p *PullsState) Select(key string) {
	if _, ok := find(p.Items.GetUntracked(), key); !ok {
		return
	}
	if p.Selected.GetUntracked() != key {
		p.Selected.Set(key)
		p.Detail.Set(PullDetail{Key: key})
	}
	p.Reload()
}

// Reload reads the selected change request with its checks, reviews and comments.
func (p *PullsState) Reload() {
	it, ok := find(p.Items.GetUntracked(), p.Selected.GetUntracked())
	cl := p.app.Client()
	if !ok || cl == nil {
		return
	}
	p.detail++
	seq, key := p.detail, it.Key()
	p.Detail.Update(func(d PullDetail) PullDetail { d.Key, d.Loading, d.Err = key, true, ""; return d })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var pr *protocol.PullRequestInfo
		var tl protocol.PRTimeline
		var prErr, tlErr error
		var wg sync.WaitGroup
		wg.Go(func() { pr, prErr = cl.GetPRChecks(ctx, it.Cwd, it.Info.Number) })
		wg.Go(func() { tl, tlErr = cl.PRTimeline(ctx, it.Cwd, it.Info.Number) })
		wg.Wait()
		p.app.Scope.Post(func() {
			if p.detail != seq {
				return
			}
			d := p.Detail.GetUntracked()
			d.Loading = false
			if err := cmp.Or(prErr, tlErr); err != nil {
				d.Err = p.app.UserError(err)
			}
			if tlErr == nil {
				d.Timeline = &tl
			}
			p.Detail.Set(d)
			if prErr == nil {
				p.replace(key, *pr)
			}
		})
	}()
}

// replace puts what was just read of a change request into its row.
func (p *PullsState) replace(key string, pr protocol.PullRequestInfo) {
	p.Items.Update(func(items []PullRequest) []PullRequest {
		items = slices.Clone(items)
		for i := range items {
			if items[i].Key() == key {
				items[i].Info = pr
			}
		}
		return items
	})
}

// act runs op for the change request it and reports how it went; done follows on the UI goroutine when it worked and the app still shows the same host.
func (p *PullsState) act(it PullRequest, op func(context.Context, *client.Client) error, done func()) {
	cl := p.app.askedClient()
	if cl == nil || p.Acting.GetUntracked() != "" {
		return
	}
	host, key := p.app.ActiveHostID.GetUntracked(), it.Key()
	p.Acting.Set(key)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := op(ctx, cl)
		p.app.Scope.Post(func() {
			same := p.app.ActiveHostID.GetUntracked() == host
			if same {
				p.Acting.Set("")
			}
			if err != nil {
				p.app.NotifyError(p.app.UserError(err))
				if same && p.Selected.GetUntracked() == key {
					p.Reload() // it may have moved on, which is why it was refused
				}
				return
			}
			if same {
				done()
			}
		})
	}()
}

// Merge merges it with method, and only at the head commit the user saw.
func (p *PullsState) Merge(it PullRequest, method string) {
	p.act(it, func(ctx context.Context, cl *client.Client) error {
		return cl.MergeChangeRequest(ctx, it.Cwd, it.Info.Number, method, it.Info.HeadSHA)
	}, func() {
		p.app.NotifyInfo(locales.PullsMerged(p.app.Scope, strconv.Itoa(it.Info.Number)))
		p.leave(it.Key())
	})
}

// leave takes a merged change request out of the list, and selects the one that takes its place.
func (p *PullsState) leave(key string) {
	shown := core.Untracked(p.app.Scope, p.Shown)
	at := slices.IndexFunc(shown, func(it PullRequest) bool { return it.Key() == key })
	p.Items.Update(func(items []PullRequest) []PullRequest {
		return slices.DeleteFunc(slices.Clone(items), func(it PullRequest) bool { return it.Key() == key })
	})
	// A list that is on its way still has it.
	if p.Loading.GetUntracked() {
		p.Refresh()
	}
	if p.Selected.GetUntracked() != key {
		return
	}
	p.detail++
	p.Selected.Set("")
	p.Detail.Set(PullDetail{})
	if shown = core.Untracked(p.app.Scope, p.Shown); at >= 0 && len(shown) > 0 {
		p.Select(shown[min(at, len(shown)-1)].Key())
	}
}

// Review submits event (protocol.PRReviewApprove, …) with body on the head commit the user saw. done runs when the forge took it.
func (p *PullsState) Review(it PullRequest, event, body string, done func()) {
	p.act(it, func(ctx context.Context, cl *client.Client) error {
		return cl.SubmitPRReview(ctx, protocol.ForgePRReviewRequest{Cwd: it.Cwd, Number: it.Info.Number, Event: event, Body: body, ExpectedHeadSHA: it.Info.HeadSHA})
	}, func() {
		p.app.NotifyInfo(locales.GitPRReviewSubmitted(p.app.Scope))
		done()
		if p.Selected.GetUntracked() == it.Key() {
			p.Reload()
		}
	})
}

// SetAutoMerge has the forge merge it with method once nothing holds it back, or takes that back.
func (p *PullsState) SetAutoMerge(it PullRequest, on bool, method string) {
	p.act(it, func(ctx context.Context, cl *client.Client) error {
		return cl.SetPRAutoMerge(ctx, it.Cwd, it.Info.Number, on, method)
	}, func() {
		text := locales.GitAutoMergeDisabled(p.app.Scope)
		if on {
			text = locales.GitAutoMergeEnabled(p.app.Scope)
		}
		p.app.NotifyInfo(text)
		if p.Selected.GetUntracked() == it.Key() {
			p.Reload()
		}
	})
}

// Sessions are the conversations of the active host that opened or named the change request, those that opened it first (tracked).
func (p *PullsState) Sessions(it PullRequest) []protocol.SessionSnapshot {
	ref, ok := protocol.ParseChangeRequestURL(it.Info.URL)
	if !ok {
		return nil
	}
	refs := p.app.SessionPRRefs.Get()
	if len(refs) == 0 {
		return nil
	}
	sessions := p.app.Sessions.Get()
	var opened, named []protocol.SessionSnapshot
	for i := range sessions {
		s := &sessions[i]
		if s.Archived || s.SideChatOf != "" {
			continue
		}
		srefs := refs[s.ID]
		if len(srefs) == 0 {
			continue
		}
		for _, r := range srefs {
			if r.URL != ref.URL {
				continue
			}
			if r.Origin == protocol.SessionPRRefCreated {
				opened = append(opened, *s)
			} else {
				named = append(named, *s)
			}
			break
		}
	}
	return append(opened, named...)
}

// ReviewAgain has the change request reviewed by an agent. The session that opened it gets a reviewer beside it; for one that no session here opened, Home gets a task to read over and send.
func (p *PullsState) ReviewAgain(it PullRequest) {
	ref, _ := protocol.ParseChangeRequestURL(it.Info.URL)
	refs := p.app.SessionPRRefs.GetUntracked()
	for _, s := range core.Untracked(p.app.Scope, func() []protocol.SessionSnapshot { return p.Sessions(it) }) {
		if slices.ContainsFunc(refs[s.ID], func(r protocol.SessionPRRef) bool {
			return r.URL == ref.URL && r.Origin == protocol.SessionPRRefCreated
		}) && !protocol.IsReviewSession(s) {
			p.app.Reviews.Start(s.ID, protocol.ReviewScopeBranch, nil, "")
			p.app.NotifyInfo(locales.PullsReviewStarted(p.app.Scope))
			p.app.OpenSession(s.ID)
			return
		}
	}
	home := p.app.Home
	home.SetProject(it.ProjectID)
	text := locales.PullsReviewTask(p.app.Scope, strconv.Itoa(it.Info.Number), it.Info.Title, it.Info.URL)
	if draft := core.Untracked(p.app.Scope, home.Draft); strings.TrimSpace(draft) != "" && !strings.Contains(draft, it.Info.URL) {
		text = draft + "\n\n" + text
	}
	home.SetDraft(text)
	home.Show(true)
}
