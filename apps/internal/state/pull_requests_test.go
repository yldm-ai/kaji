package state

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPullRequestBlock(t *testing.T) {
	yes, no := true, false
	failed := []protocol.CICheck{{Name: "test", Status: "completed", Conclusion: "failure"}}
	running := []protocol.CICheck{{Name: "test", Status: "in_progress"}}
	for name, c := range map[string]struct {
		pr   protocol.PullRequestInfo
		want PullBlock
	}{
		"clean":                    {protocol.PullRequestInfo{Mergeable: &yes, MergeStateStatus: "CLEAN"}, PullBlockNone},
		"approved":                 {protocol.PullRequestInfo{Mergeable: &yes, MergeStateStatus: "CLEAN", ReviewDecision: "approved"}, PullBlockNone},
		"optional checks run":      {protocol.PullRequestInfo{Mergeable: &yes, MergeStateStatus: "UNSTABLE", Checks: running}, PullBlockNone},
		"a check failed":           {protocol.PullRequestInfo{Mergeable: &yes, MergeStateStatus: "UNSTABLE", Checks: failed}, PullBlockChecks},
		"required checks run":      {protocol.PullRequestInfo{Mergeable: &yes, MergeStateStatus: "BLOCKED", Checks: running}, PullBlockForge},
		"conflict":                 {protocol.PullRequestInfo{Mergeable: &no, MergeStateStatus: "DIRTY"}, PullBlockConflict},
		"conflict of a draft":      {protocol.PullRequestInfo{Mergeable: &no, MergeStateStatus: "DIRTY", Draft: true}, PullBlockConflict},
		"draft":                    {protocol.PullRequestInfo{State: "draft", Mergeable: &yes, MergeStateStatus: "DRAFT"}, PullBlockDraft},
		"changes requested":        {protocol.PullRequestInfo{Mergeable: &yes, MergeStateStatus: "CLEAN", ReviewDecision: "changes_requested"}, PullBlockChanges},
		"review required":          {protocol.PullRequestInfo{Mergeable: &yes, MergeStateStatus: "BLOCKED", ReviewDecision: "review_required"}, PullBlockReview},
		"behind":                   {protocol.PullRequestInfo{Mergeable: &yes, MergeStateStatus: "BEHIND"}, PullBlockBehind},
		"not worked out":           {protocol.PullRequestInfo{MergeStateStatus: "UNKNOWN"}, PullBlockUnknown},
		"says nothing":             {protocol.PullRequestInfo{}, PullBlockUnknown},
		"merged":                   {protocol.PullRequestInfo{State: "merged", Mergeable: &yes, MergeStateStatus: "CLEAN"}, PullBlockClosed},
		"Gitea, which has no more": {protocol.PullRequestInfo{Mergeable: &yes}, PullBlockNone},
		"Gitea conflict":           {protocol.PullRequestInfo{Mergeable: &no}, PullBlockConflict},
		"GitLab":                   {protocol.PullRequestInfo{MergeStateStatus: "mergeable"}, PullBlockNone},
		"GitLab conflict":          {protocol.PullRequestInfo{MergeStateStatus: "conflict"}, PullBlockConflict},
		"GitLab, not approved":     {protocol.PullRequestInfo{Mergeable: &no, MergeStateStatus: "not_approved"}, PullBlockReview},
		"GitLab, discussions open": {protocol.PullRequestInfo{MergeStateStatus: "discussions_not_resolved"}, PullBlockForge},
	} {
		c.pr.Number = 7
		if c.pr.State == "" {
			c.pr.State = "open"
		}
		if got := (PullRequest{Info: c.pr}).Block(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func pullsState(t *testing.T) (*nsgotest.App, *AppState) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	})
	return app, s
}

func onGraph(app *nsgotest.App, fn func()) {
	app.Post(fn)
	app.Settle()
}

func TestPullsFilterAndKeepWhatIsKnown(t *testing.T) {
	app, s := pullsState(t)
	onGraph(app, func() {
		p, now, yes, no := s.Pulls, s.Scope.Now(), true, false
		pr := func(repo string, n int, age time.Duration, info protocol.PullRequestInfo) protocol.PullRequestInfo {
			info.Number, info.State, info.UpdatedAt = n, "open", now.Add(-age)
			info.URL = "https://github.com/acme/" + repo + "/pull/" + map[int]string{1: "1", 2: "2", 3: "3", 4: "4"}[n]
			return info
		}
		sources := []pullSource{{id: "a", name: "nsh", path: "/nsh", remote: "r1"}, {id: "b", name: "kit", path: "/kit", remote: "r2"}, {id: "c", name: "scratch", path: "/scratch"}}
		nsh := []protocol.PullRequestInfo{
			pr("nsh", 1, time.Hour, protocol.PullRequestInfo{Title: "Ready", Mergeable: &yes, MergeStateStatus: "CLEAN"}),
			pr("nsh", 2, time.Minute, protocol.PullRequestInfo{Title: "Clashes", Mergeable: &no, MergeStateStatus: "DIRTY"}),
		}
		kit := []protocol.PullRequestInfo{pr("kit", 3, 11*24*time.Hour, protocol.PullRequestInfo{Title: "Old", Mergeable: &yes, MergeStateStatus: "BLOCKED"})}
		p.apply(sources, [][]protocol.PullRequestInfo{nsh, kit, nil}, []error{nil, nil, errors.New("no remote")})

		numbers := func() (out []int) {
			for _, it := range core.Untracked(s.Scope, p.Shown) {
				out = append(out, it.Info.Number)
			}
			return out
		}
		expect := func(what string, want ...int) {
			t.Helper()
			if got := numbers(); !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", what, got, want)
			}
		}
		expect("all, the newest first", 2, 1, 3)
		if f := p.Failures.GetUntracked(); len(f) != 0 {
			t.Errorf("a project without a remote is a failure: %+v", f)
		}
		p.Filter.Set(PullsMergeable)
		expect("mergeable", 1)
		p.Filter.Set(PullsConflict)
		expect("conflict", 2)
		p.Filter.Set(PullsStale)
		expect("stale", 3)
		p.Filter.Set(PullsAll)
		p.Repository.Set("acme/kit")
		expect("one repository", 3)
		p.Repository.Set("")
		p.Query.Set("clash")
		expect("a search", 2)
		p.Query.Set("")

		// A repository that does not answer keeps its rows, and the other loses the one that was merged.
		p.apply(sources, [][]protocol.PullRequestInfo{nsh[1:], nil, nil}, []error{nil, errors.New("timed out"), errors.New("no remote")})
		expect("after a failure", 2, 3)
		if f := p.Failures.GetUntracked(); len(f) != 1 || f[0].Project != "kit" {
			t.Errorf("failures = %+v", f)
		}

		// Another host starts with nothing.
		p.Selected.Set("https://github.com/acme/nsh/pull/2")
		p.reset()
		expect("another host")
		if p.Selected.GetUntracked() != "" || p.Loaded.GetUntracked() {
			t.Error("the selection outlived its host")
		}
	})
}

func TestPullSourcesAskEachRepositoryOnce(t *testing.T) {
	got := pullSources([]protocol.Project{
		{ID: "1", Name: "kaji", Path: "/a", IsGitRepo: true, RemoteURL: "https://github.com/acme/kaji.git"},
		{ID: "2", Name: "kaji again", Path: "/b", IsGitRepo: true, RemoteURL: "https://github.com/Acme/kaji"},
		{ID: "3", Name: "notes", Path: "/c"},
		{ID: "4", Name: "local", Path: "/d", IsGitRepo: true},
		{ID: "5", Name: "local too", Path: "/e", IsGitRepo: true},
	})
	var ids []string
	for _, s := range got {
		ids = append(ids, s.id)
	}
	if want := []string{"1", "4", "5"}; !slices.Equal(ids, want) {
		t.Errorf("asked %v, want %v", ids, want)
	}
}

func TestPullDetailReviews(t *testing.T) {
	d := PullDetail{Timeline: &protocol.PRTimeline{Items: []protocol.PRTimelineItem{
		{Kind: "review", Author: "lin", ReviewState: "changes_requested", Body: "Needs a test"},
		{Kind: "comment", Author: "ada", Body: "Done"},
		{Kind: "review", Author: "lin", ReviewState: "commented", Body: "Thanks"},
		{Kind: "review", Author: "lin", ReviewState: "approved"},
	}}}
	if n := d.Verdicts(); n != 2 {
		t.Errorf("%d verdicts, want 2", n)
	}
	if r, ok := d.LatestReview(); !ok || r.Body != "Thanks" {
		t.Errorf("latest review = %+v, %v", r, ok)
	}
	if _, ok := (PullDetail{}).LatestReview(); ok {
		t.Error("a review before anything was read")
	}
}

func TestPullSessionsOpenedItFirst(t *testing.T) {
	app, s := pullsState(t)
	onGraph(app, func() {
		const url = "https://github.com/acme/nsh/pull/8"
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "named"}, {ID: "opened"}, {ID: "archived", Archived: true}, {ID: "other"}})
		s.SessionPRRefs.Set(map[string][]protocol.SessionPRRef{
			"named":    {{URL: url, Origin: "mentioned"}},
			"opened":   {{URL: url, Origin: protocol.SessionPRRefCreated}},
			"archived": {{URL: url, Origin: protocol.SessionPRRefCreated}},
			"other":    {{URL: "https://github.com/acme/nsh/pull/9", Origin: protocol.SessionPRRefCreated}},
		})
		var ids []string
		for _, a := range core.Untracked(s.Scope, func() []protocol.SessionSnapshot {
			return s.Pulls.Sessions(PullRequest{Info: protocol.PullRequestInfo{URL: url}})
		}) {
			ids = append(ids, a.ID)
		}
		if want := []string{"opened", "named"}; !slices.Equal(ids, want) {
			t.Errorf("sessions %v, want %v", ids, want)
		}
	})
}

func TestPullTargets(t *testing.T) {
	sources := []pullSource{{id: "a", name: "nsh", path: "/nsh", remote: "git@github.com:acme/nsh"}, {id: "b", name: "kit", path: "/kit", remote: "https://git.acme.dev/ui/kit"}, {id: "c", name: "scratch", path: "/scratch"}}
	for query, want := range map[string][]string{
		"12":                                  {"a#12", "b#12"},
		" #12 ":                               {"a#12", "b#12"},
		"https://github.com/Acme/nsh/pull/12": {"a#12"},
		"https://github.com/acme/nsh/pull/12/files":      {"a#12"},
		"https://git.acme.dev/ui/kit/-/merge_requests/4": {"b#4"},
		"https://github.com/acme/other/pull/12":          nil,
		"0":                                              nil,
		"#":                                              nil,
		"-3":                                             nil,
		"android 14":                                     nil,
		"99999999999":                                    nil,
		"":                                               nil,
	} {
		var got []string
		for _, target := range pullTargets(query, sources) {
			got = append(got, target.Key())
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q names %q, want %q", query, got, want)
		}
	}
}

func TestAnOpenedPullStaysAndIsNotCounted(t *testing.T) {
	app, s := pullsState(t)
	onGraph(app, func() {
		p, now := s.Pulls, s.Scope.Now()
		s.Projects.Set([]protocol.Project{{ID: "a", Name: "nsh", Path: "/nsh", IsGitRepo: true, RemoteURL: "https://github.com/acme/nsh.git"}})
		sources := pullSources(s.Projects.GetUntracked())
		pr := func(n int, state string, age time.Duration) protocol.PullRequestInfo {
			return protocol.PullRequestInfo{Number: n, State: state, Title: "Change", URL: "https://github.com/acme/nsh/pull/" + strconv.Itoa(n), UpdatedAt: now.Add(-age)}
		}
		targets := func(query string) int {
			p.Query.Set(query)
			return len(core.Untracked(s.Scope, p.Targets))
		}
		numbers := func() (out []int) {
			for _, it := range core.Untracked(s.Scope, p.Shown) {
				out = append(out, it.Info.Number)
			}
			return out
		}
		list := [][]protocol.PullRequestInfo{{pr(9, "open", time.Hour), pr(7, "open", 3*time.Hour)}}
		p.apply(sources, list, []error{nil})
		if targets("9") != 0 || targets("3") != 1 {
			t.Error("the search offers one of the list, or not the other")
		}
		opened := newPullRequest(sources[0], pr(3, "merged", 2*time.Hour))
		opened.Opened = true
		p.Filter.Set(PullsConflict)
		p.insert(opened)
		if p.Selected.GetUntracked() != opened.Key() || p.Filter.GetUntracked() != PullsAll || targets("3") != 0 {
			t.Error("the opened one is not on show")
		}
		p.Query.Set("https://github.com/acme/nsh/pull/3/files")
		if got := numbers(); !slices.Equal(got, []int{3}) {
			t.Errorf("its address shows %v", got)
		}
		p.Query.Set("")
		p.apply(sources, list, []error{nil})
		if got := numbers(); !slices.Equal(got, []int{9, 3, 7}) || p.Selected.GetUntracked() != opened.Key() {
			t.Errorf("read again, the list has %v and %q is selected", got, p.Selected.GetUntracked())
		}
		if n := core.Untracked(s.Scope, func() int { return p.Count(PullsAll) }); n != 2 {
			t.Errorf("%d open, want 2", n)
		}
	})
}

func TestPullCountsAgreeWithEachFilter(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.SinglePane.Set(true)
	now := cx.Now()
	yes, no := true, false
	app.Pulls.Items.Set([]PullRequest{
		{Repository: "a/1", Info: protocol.PullRequestInfo{Number: 1, State: "open", Mergeable: &yes, MergeStateStatus: "CLEAN", UpdatedAt: now}},
		{Repository: "a/2", Info: protocol.PullRequestInfo{Number: 2, State: "open", Mergeable: &no, MergeStateStatus: "DIRTY", UpdatedAt: now.Add(-10 * 24 * time.Hour)}},
		{Repository: "a/3", Opened: true, Info: protocol.PullRequestInfo{Number: 3, State: "open", Mergeable: &yes, MergeStateStatus: "CLEAN", UpdatedAt: now}},
	})
	counts := app.Pulls.Counts()
	for _, f := range PullFilters {
		if got, want := counts.For(f), app.Pulls.Count(f); got != want {
			t.Errorf("Counts().For(%s) = %d, want %d", f, got, want)
		}
	}
}

func TestPullsCountsAndSortParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := cx.Now()
	yes, no := true, false
	items := []PullRequest{
		{ProjectID: "p1", Repository: "acme/a", Info: protocol.PullRequestInfo{Number: 1, State: "open", Mergeable: &yes, MergeStateStatus: "CLEAN", UpdatedAt: now.Add(-2 * time.Hour)}},
		{ProjectID: "p1", Repository: "acme/a", Info: protocol.PullRequestInfo{Number: 2, State: "open", URL: "https://github.com/acme/a/pull/2", Mergeable: &no, MergeStateStatus: "DIRTY", UpdatedAt: now.Add(-1 * time.Hour)}},
		{ProjectID: "p2", Repository: "acme/b", Info: protocol.PullRequestInfo{Number: 3, State: "open", URL: "https://github.com/acme/b/pull/3", Mergeable: &yes, MergeStateStatus: "BLOCKED", UpdatedAt: now.Add(-12 * 24 * time.Hour)}},
		{ProjectID: "p2", Repository: "acme/b", Info: protocol.PullRequestInfo{Number: 4, State: "merged", URL: "https://github.com/acme/b/pull/4", Mergeable: &no, MergeStateStatus: "DIRTY", UpdatedAt: now}},
		{ProjectID: "p2", Repository: "acme/b", Opened: true, Info: protocol.PullRequestInfo{Number: 5, State: "open", Mergeable: &yes, MergeStateStatus: "CLEAN", UpdatedAt: now.Add(-1 * time.Hour)}},
	}
	for i := range items {
		if got, want := (&items[i]).keyPtr(), items[i].Key(); got != want {
			t.Errorf("keyPtr[%d] = %q, want %q", i, got, want)
		}
		if got, want := (&items[i]).blockPtr(), items[i].Block(); got != want {
			t.Errorf("blockPtr[%d] = %q, want %q", i, got, want)
		}
		if got, want := (&items[i]).conflictsPtr(), items[i].Conflicts(); got != want {
			t.Errorf("conflictsPtr[%d] = %v, want %v", i, got, want)
		}
		if got, want := (&items[i]).stalePtr(now), items[i].Stale(now); got != want {
			t.Errorf("stalePtr[%d] = %v, want %v", i, got, want)
		}
	}

	sorted := slices.Clone(items)
	sortPulls(sorted)
	// Stable descending sort by UpdatedAt: #4 (now), #2 (-1h, idx 1), #5 (-1h, idx 4), #1 (-2h), #3 (-12d).
	wantOrder := []int{4, 2, 5, 1, 3}
	gotOrder := []int{sorted[0].Info.Number, sorted[1].Info.Number, sorted[2].Info.Number, sorted[3].Info.Number, sorted[4].Info.Number}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("sortPulls order = %v, want %v", gotOrder, wantOrder)
	}

	app.Pulls.Items.Set(sorted)
	counts := app.Pulls.Counts()
	if counts.All != 4 || counts.Mergeable != 1 || counts.Conflict != 2 || counts.Stale != 1 {
		t.Fatalf("Counts() = %+v, want {All:4 Mergeable:1 Conflict:2 Stale:1}", counts)
	}
	for _, f := range PullFilters {
		if got, want := counts.For(f), app.Pulls.Count(f); got != want {
			t.Errorf("Counts().For(%s) = %d, want %d", f, got, want)
		}
	}
}

func TestNoteCheckoutStatusUnchangedSkipsClone(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	st := protocol.CheckoutStatus{
		Cwd:        "/repo/app/wt-1",
		IsGitRepo:  true,
		Branch:     "feat/x",
		BaseBranch: "main",
		Ahead:      1,
		Dirty:      false,
	}
	s.Workspaces.Set([]protocol.Workspace{
		{ID: "ws-1", Cwd: "/repo/app/wt-1", CheckoutStatus: &st},
		{ID: "ws-2", Cwd: "/repo/app/wt-2"},
	})
	updates := 0
	cx.Effect(func() {
		_ = s.Workspaces.Get()
		updates++
	})
	if updates != 1 {
		t.Fatalf("initial updates = %d, want 1", updates)
	}

	// Same status with non-canonical cwd should not publish a new slice.
	s.noteCheckoutStatus("/repo/app/wt-1/.", st)
	if updates != 1 {
		t.Fatalf("unchanged status triggered Workspaces update: updates=%d", updates)
	}

	// Changed status updates matching workspace and triggers signal.
	changed := st
	changed.Ahead = 2
	s.noteCheckoutStatus("/repo/app/wt-1/.", changed)
	if updates != 2 {
		t.Fatalf("changed status did not trigger update: updates=%d", updates)
	}
	if got := s.Workspaces.GetUntracked()[0].CheckoutStatus; got == nil || got.Ahead != 2 {
		t.Fatalf("updated CheckoutStatus = %+v, want Ahead=2", got)
	}
}
