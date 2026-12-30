package screens

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pullStep is the question the page asks before it changes something on the forge.
type pullStep string

const (
	pullMerge   pullStep = "merge"
	pullApprove pullStep = "approve"
	pullChanges pullStep = "changes"
)

// pullSessionsShown is how many sessions of a change request its card lists.
const pullSessionsShown = 5

// The list is at least pullsListLeast wide, which holds the names of the filters in every language and leaves the merge buttons two to a row in the smallest window. It tells how many each has from pullsListCounts on. The line under its title has the numbers at any width.
const (
	pullsListLeast  core.Points = 240
	pullsListCounts core.Points = 310
)

// pullsPage is what the parts of the page share. asked is the change request a question is about, as it was when the question was put: the forge gets the commit the user saw.
type pullsPage struct {
	app    *state.AppState
	pulls  *state.PullsState
	colors ui.Colors
	now    *core.Signal[time.Time]
	step   *core.Signal[pullStep]
	asked  *core.Signal[state.PullRequest]
	text   *core.Signal[string]
}

// PullRequestsScreen lists the open change requests of every project of the active host, with the selected one beside the list.
func PullRequestsScreen(cx *core.Scope, app *state.AppState) core.Node {
	p := &pullsPage{
		app: app, pulls: app.Pulls, colors: ui.ColorsOf(cx), now: usageview.MinuteClock(cx),
		step:  core.NewSignal(cx, pullStep("")),
		asked: core.NewSignalFunc(cx, state.PullRequest{}, nil),
		text:  core.NewSignal(cx, ""),
	}
	p.pulls.Follow(cx, state.PullsPageAge)
	if p.pulls.Selected.GetUntracked() != "" {
		p.pulls.Reload()
	}
	// Something is always open beside a list that has anything.
	cx.Effect(func() {
		shown := p.pulls.Shown()
		if p.pulls.Selected.Get() == "" && len(shown) > 0 {
			cx.Untrack(func() { p.pulls.Select(shown[0].Key()) })
		}
	})
	for key, run := range map[string]func(state.PullRequest){
		"1": func(it state.PullRequest) {
			if it.Block() == state.PullBlockNone {
				p.ask(pullMerge, it)
			}
		},
		"2": func(it state.PullRequest) { p.ask(pullChanges, it) },
		"3": p.pulls.ReviewAgain,
	} {
		cx.OnKeyWith(key, core.KeyOptions{When: core.KeyNotEditing}, func() {
			var it state.PullRequest
			var ok bool
			cx.Untrack(func() { it, ok = p.pulls.Current() })
			if ok && p.pulls.Acting.GetUntracked() == "" {
				run(it)
			}
		})
	}
	width := core.NewSignal(cx, core.Points(0))
	pane := core.NewMemo(cx, func() core.Points { return min(330, max(pullsListLeast, width.Get()*0.36)) })
	return core.View{TestID: "screen-pull-requests", OnLayout: func(b core.Bounds) { width.Set(b.Size.Width) },
		Style:     core.Style{Direction: core.Row, FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
		StyleFunc: theme.Filled(p.colors.Background),
		Children: []core.Node{
			core.View{TestID: "pulls-list-pane", Style: core.Style{FlexShrink: core.NoShrink, MinHeight: core.Pt(0), Borders: core.Edges{Right: 1}}, StyleFunc: func() core.Style {
				return core.Style{Width: core.Pt(pane.Get()), BorderColors: core.EdgeColors{Right: p.colors.Line()}}
			}, Children: []core.Node{p.list(cx, func() bool { return pane.Get() >= pullsListCounts })}},
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
				core.Show{When: func() bool { _, ok := p.pulls.Current(); return ok }, Then: func(*core.Scope) core.Node {
					// Another change request starts at its top, with nothing expanded.
					return core.Each(func() []string { return []string{p.pulls.Selected.Get()} }, func(key string) string { return key }, func(cx *core.Scope, _ func() string, _ func() int) core.Node {
						return p.detail(cx)
					})
				}, Else: func(cx *core.Scope) core.Node {
					return core.Show{When: func() bool { return len(p.pulls.Items.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
						return p.note(cx, "pulls-choose", lucide.GitPullRequest, func() string { return locales.PullsChoose(cx) }, nil)
					}}
				}},
			}},
			p.questions(cx),
		}}
}

// marked is the fill of what is chosen, a share of the text's color that shows in every palette.
func (p *pullsPage) marked(share float32) core.Color {
	return ui.Mix(p.colors.Background(), p.colors.Text(), share)
}

func (p *pullsPage) ask(step pullStep, it state.PullRequest) {
	p.asked.Set(it)
	p.text.Set("")
	p.step.Set(step)
}

// note is a page or a list that has nothing to show, and why.
func (p *pullsPage) note(_ *core.Scope, id string, icon func() *core.SVG, title, detail func() string) core.Node {
	children := []core.Node{
		theme.Icon(icon, 22, p.colors.Faint),
		core.Text{ContentFunc: title, Style: core.Style{FontSize: 13.5, FontWeight: ui.Medium, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(p.colors.Muted)},
	}
	if detail != nil {
		children = append(children, core.Text{ContentFunc: detail, Style: core.Style{FontSize: 12.5, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(p.colors.Faint)})
	}
	return core.View{TestID: id, Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(24)}, Children: children}
}

func (p *pullsPage) list(cx *core.Scope, counts func() bool) core.Node {
	colors, pulls := p.colors, p.pulls
	searching := core.NewSignal(cx, pulls.Query.GetUntracked() != "")
	pullCounts := core.NewMemo(cx, pulls.Counts)
	summary := func() string {
		c := pullCounts.Get()
		return locales.PullsConflictCount(cx, c.Conflict) + " · " + locales.PullsStaleCount(cx, c.Stale) + " · " + locales.PullsTotalCount(cx, c.All)
	}
	shown := core.NewMemoFunc(cx, pulls.Shown, samePulls)
	targets := core.NewMemoFunc(cx, pulls.Targets, slices.Equal)
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.Edges{Top: 14, Left: 14, Right: 12, Bottom: 8}, Gap: 10, FlexShrink: core.NoShrink}, Children: []core.Node{
			core.View{Style: core.Style{Gap: 1}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: []core.Node{
					core.Text{TestID: "pulls-title", ContentFunc: func() string {
						if !pulls.Loaded.Get() {
							return locales.PullsTitle(cx)
						}
						return locales.PullsMergeableCount(cx, pullCounts.Get().Mergeable)
					}, MaxLines: 2, Style: core.Style{FontSize: 19, FontWeight: ui.Semibold, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
					motion.IconButton{TestID: "pulls-search-toggle", Icon: lucide.Search, Size: 28, IconSize: 15, LabelFunc: func() string { return locales.PullsSearch(cx) }, Selected: searching.Get, OnPress: func() {
						searching.Update(func(on bool) bool { return !on })
						pulls.Query.Set("")
					}},
					core.Show{When: pulls.Loading.Get, Then: func(cx *core.Scope) core.Node {
						return core.View{TestID: "pulls-loading", Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
							ui.Spinner{Size: 14, LabelFunc: func() string { return locales.PullsLoading(cx) }},
						}}
					}, Else: func(cx *core.Scope) core.Node {
						return motion.IconButton{TestID: "pulls-refresh", Icon: lucide.RefreshCw, Size: 28, IconSize: 15, LabelFunc: func() string { return locales.PullsRefresh(cx) }, OnPress: func() {
							pulls.Refresh()
							if pulls.Selected.GetUntracked() != "" {
								pulls.Reload()
							}
						}}
					}},
				}},
				core.Show{When: pulls.Loaded.Get, Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "pulls-summary", ContentFunc: summary, MaxLines: 2, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)}
				}},
			}},
			core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
				return motion.Input{TestID: "pulls-search", AutoFocus: true, Value: pulls.Query.Get, OnChange: pulls.Query.Set, LabelFunc: func() string { return locales.PullsSearch(cx) }, PlaceholderFunc: func() string { return locales.PullsSearchHint(cx) }, OnSubmit: func(string) {
					// Enter opens what the search names when nothing else could be meant.
					if found := targets.GetUntracked(); len(found) == 1 && len(shown.GetUntracked()) == 0 {
						pulls.Open(found[0])
					}
				}}
			}},
			p.filters(cx, counts, pullCounts.Get),
			p.repositories(cx),
		}},
		core.Scroll{TestID: "pulls-scroll", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Left: 8, Right: 8, Bottom: 12}, Gap: 4}, Children: []core.Node{
				core.Each(pulls.Failures.Get, func(f state.PullFailure) string { return f.Project }, func(cx *core.Scope, item func() state.PullFailure, _ func() int) core.Node {
					return core.View{TestID: "pulls-failure-" + item().Project, Style: core.Style{Padding: core.Symmetric(8, 10), Gap: 2, CornerRadius: 8}, StyleFunc: theme.Filled(colors.Inset), Children: []core.Node{
						core.Text{ContentFunc: func() string { return locales.PullsReadFailed(cx, item().Project) }, Style: core.Style{FontSize: 12.5, FontWeight: ui.Medium}, StyleFunc: func() core.Style { return core.Style{Color: theme.TextWarning(cx.Dark())} }},
						core.Text{ContentFunc: func() string { return item().Message }, MaxLines: 3, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)},
					}}
				}),
				core.EachFunc(shown.Get, state.PullRequest.Key, samePull, func(cx *core.Scope, item func() state.PullRequest, _ func() int) core.Node { return p.card(cx, item) }),
				core.Each(targets.Get, state.PullTarget.Key, func(cx *core.Scope, item func() state.PullTarget, _ func() int) core.Node { return p.target(cx, item) }),
				core.Show{When: pulls.Capped.Get, Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "pulls-capped", ContentFunc: func() string { return locales.PullsCapped(cx) }, Style: core.Style{FontSize: 12, Padding: core.Symmetric(8, 6)}, StyleFunc: theme.Colored(colors.Faint)}
				}},
			}},
			core.Show{When: func() bool { return len(shown.Get()) == 0 && len(targets.Get()) == 0 && len(pulls.Failures.Get()) == 0 }, Then: func(cx *core.Scope) core.Node { return p.empty(cx) }},
		}},
	}}
}

// empty says why the list has no row.
func (p *pullsPage) empty(cx *core.Scope) core.Node {
	connected := func() bool { return p.app.ConnStatus.Get() == "connected" }
	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch {
		case p.pulls.Elsewhere():
			return p.note(cx, "pulls-elsewhere", lucide.GitPullRequest, func() string { return locales.PullsElsewhere(cx) }, nil)
		case len(p.pulls.Items.Get()) > 0:
			return p.note(cx, "pulls-no-match", lucide.ListFilter, func() string { return locales.PullsNoMatch(cx) }, nil)
		case p.pulls.Loaded.Get():
			return p.note(cx, "pulls-empty", lucide.GitPullRequest, func() string { return locales.PullsEmpty(cx) }, func() string { return locales.PullsEmptyDetail(cx) })
		case connected():
			return p.note(cx, "pulls-reading", lucide.GitPullRequest, func() string { return locales.PullsLoading(cx) }, nil)
		}
		return p.note(cx, "pulls-not-connected", lucide.Unplug, func() string { return locales.PullsNotConnected(cx) }, nil)
	})
}

func equalBoolPtr(a, b *bool) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func equalCICheck(a, b protocol.CICheck) bool {
	return a.Name == b.Name &&
		a.Status == b.Status &&
		a.Conclusion == b.Conclusion &&
		a.URL == b.URL &&
		slices.Equal(a.Traits, b.Traits)
}

func equalPullRequestInfo(a, b protocol.PullRequestInfo) bool {
	return a.Number == b.Number &&
		a.Title == b.Title &&
		a.Body == b.Body &&
		a.State == b.State &&
		a.URL == b.URL &&
		a.Author == b.Author &&
		a.HeadBranch == b.HeadBranch &&
		a.BaseBranch == b.BaseBranch &&
		a.Draft == b.Draft &&
		equalBoolPtr(a.Mergeable, b.Mergeable) &&
		a.MergeStateStatus == b.MergeStateStatus &&
		a.AutoMerge == b.AutoMerge &&
		slices.EqualFunc(a.Checks, b.Checks, equalCICheck) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt) &&
		screens.EqualTimePtr(a.MergedAt, b.MergedAt) &&
		a.HeadSHA == b.HeadSHA &&
		a.Forge == b.Forge &&
		a.ProjectPath == b.ProjectPath &&
		a.ReviewDecision == b.ReviewDecision &&
		a.Additions == b.Additions &&
		a.Deletions == b.Deletions &&
		a.ChangedFiles == b.ChangedFiles
}

func samePull(a, b state.PullRequest) bool {
	return a.ProjectID == b.ProjectID &&
		a.Cwd == b.Cwd &&
		a.Repository == b.Repository &&
		equalPullRequestInfo(a.Info, b.Info) &&
		a.Opened == b.Opened
}

func samePulls(a, b []state.PullRequest) bool { return slices.EqualFunc(a, b, samePull) }

// filters are the four views of the list, each with how many change requests it has where counts says there is room.
func (p *pullsPage) filters(cx *core.Scope, counts func() bool, pullCounts func() state.PullCounts) core.Node {
	names := map[state.PullFilter]func(*core.Scope) string{
		state.PullsAll: locales.PullsFilterAll, state.PullsMergeable: locales.PullsFilterMergeable, state.PullsConflict: locales.PullsFilterConflict, state.PullsStale: locales.PullsFilterStale,
	}
	children := make([]core.Node, 0, len(state.PullFilters))
	for _, f := range state.PullFilters {
		on := func() bool { return p.pulls.Filter.Get() == f }
		count := func() string { return strconv.Itoa(pullCounts().For(f)) }
		children = append(children, motion.Button{TestID: "pulls-filter-" + string(f), LabelFunc: func() string { return names[f](cx) + " " + count() }, Selected: on, OnPress: func(core.PressEvent) { p.pulls.Filter.Set(f) },
			Style: core.Style{Direction: core.Row, FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, Height: core.Pt(26), Padding: core.Symmetric(0, 3), CornerRadius: 13},
			StyleFunc: func() core.Style {
				if on() {
					return core.Style{Background: p.marked(0.12), Color: p.colors.Text()}
				}
				return core.Style{Color: p.colors.Muted()}
			}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return names[f](cx) }, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium}},
				core.Show{When: counts, Then: func(*core.Scope) core.Node {
					return core.Text{ContentFunc: count, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(p.colors.Faint)}
				}},
			}})
	}
	return core.View{TestID: "pulls-filters", Style: core.Style{Direction: core.Row, Padding: core.All(2), CornerRadius: 15, BorderWidth: 1}, StyleFunc: func() core.Style {
		return core.Style{Background: p.colors.Inset(), BorderColor: p.colors.Line()}
	}, Children: children}
}

// repositories narrows the list to one repository, where there are several.
func (p *pullsPage) repositories(cx *core.Scope) core.Node {
	pulls := p.pulls
	repos := core.NewMemoFunc(cx, pulls.Repositories, slices.Equal).Get
	chip := func(id string, name func() string, repo string) core.Node {
		on := func() bool { return pulls.Repository.Get() == repo }
		return motion.Button{TestID: id, LabelFunc: name, Selected: on, OnPress: func(core.PressEvent) { pulls.Repository.Set(repo) }, Style: core.Style{Padding: core.Symmetric(2, 7), CornerRadius: 5, MaxWidth: core.Pct(100)}, StyleFunc: func() core.Style {
			if on() {
				return core.Style{Background: p.marked(0.08), Color: p.colors.Text()}
			}
			return core.Style{Color: p.colors.Muted()}
		}, Children: []core.Node{core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 12}}}}
	}
	return core.Show{When: func() bool { return len(repos()) > 1 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "pulls-repositories", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4}, Children: []core.Node{
			chip("pulls-repository-all", func() string { return locales.PullsFilterAll(cx) }, ""),
			core.Each(repos, func(r string) string { return r }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
				repo := item()
				return chip("pulls-repository-"+repo, func() string { return repo[strings.LastIndexByte(repo, '/')+1:] }, repo)
			}),
		}}
	}}
}

// pill is a label on a color of its own, with the text in whichever of black and white reads better on it.
func pill(id string, text func() string, fill func() core.Color) core.Node {
	return core.Text{TestID: id, ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontWeight: ui.Semibold, Padding: core.Symmetric(2, 8), CornerRadius: 10, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{Background: fill(), Color: legibleOn(fill())}
	}}
}

func legibleOn(fill core.Color) core.Color {
	white, black := core.RGB(0xffffff), core.RGB(0x101010)
	// White stays while it reads at all, as on the forges' own labels.
	if theme.Contrast(white, fill) >= 3 {
		return white
	}
	return black
}

// verdict is what the reviews of a change request, or its being a draft, say about it: "" for nothing.
func verdict(cx *core.Scope, pr protocol.PullRequestInfo) (text string, fill core.Color) {
	switch {
	case pr.ReviewDecision == "approved":
		return locales.GitPRReviewApproved(cx), theme.StatusSuccess(cx.Dark())
	case pr.ReviewDecision == "changes_requested":
		return locales.GitPRReviewChangesRequested(cx), theme.StatusDanger(cx.Dark())
	case pr.Draft || pr.State == "draft":
		return locales.PullsDraft(cx), ui.ColorsOf(cx).Muted()
	case pr.ReviewDecision == "review_required":
		return locales.PullsReviewRequired(cx), theme.StatusWarning(cx.Dark())
	}
	return "", 0
}

func verdictPill(cx *core.Scope, id string, pr func() protocol.PullRequestInfo) core.Node {
	text := func() string { t, _ := verdict(cx, pr()); return t }
	return core.Show{When: func() bool { return text() != "" }, Then: func(cx *core.Scope) core.Node {
		return pill(id, text, func() core.Color { _, c := verdict(cx, pr()); return c })
	}}
}

// card is one row of the list.
func (p *pullsPage) card(cx *core.Scope, item func() state.PullRequest) core.Node {
	key := core.Untracked(cx, item).Key()
	id := pullID(core.Untracked(cx, item))
	on := func() bool { return p.pulls.Selected.Get() == key }
	tag := func(suffix string, when func() bool, text func(*core.Scope) string, color func(bool) core.Color) core.Node {
		return core.Show{When: when, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "pull-" + suffix + "-" + id, ContentFunc: func() string { return text(cx) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontWeight: ui.Medium, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Color: color(cx.Dark())} }}
		}}
	}
	return motion.Button{TestID: "pull-" + id, LabelFunc: func() string {
		return item().Info.Title + ", " + item().ShortRepository() + "#" + strconv.Itoa(item().Info.Number)
	}, Selected: on,
		OnPress: func(core.PressEvent) { p.pulls.Select(key) },
		Style:   core.Style{Padding: core.Symmetric(10, 10), Gap: 7, CornerRadius: 10},
		StyleFunc: func() core.Style {
			if on() {
				return core.Style{Background: p.marked(0.08)}
			}
			return core.Style{}
		}, Children: []core.Node{
			core.Text{ContentFunc: func() string { return item().Info.Title }, MaxLines: 2, Style: core.Style{FontSize: 13.5, LineHeight: 18, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Text)},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				tag("merged", func() bool { return item().Info.State == "merged" }, locales.PullsStateMerged, func(bool) core.Color { return p.colors.Muted() }),
				tag("closed", func() bool { return item().Info.State == "closed" }, locales.PullsStateClosed, func(bool) core.Color { return p.colors.Muted() }),
				verdictPill(cx, "pull-verdict-"+id, func() protocol.PullRequestInfo { return item().Info }),
				tag("conflict", func() bool { return item().Conflicts() }, locales.PullsFilterConflict, theme.TextWarning),
				tag("checks", func() bool { return item().Block() == state.PullBlockChecks }, locales.PullsBlockChecks, theme.TextDanger),
				tag("mergeable", func() bool {
					text, _ := verdict(cx, item().Info)
					return text == "" && item().Block() == state.PullBlockNone
				}, locales.PullsFilterMergeable, theme.TextSuccess),
				core.View{Style: core.Style{FlexGrow: 1}},
				core.Text{ContentFunc: func() string {
					return item().ShortRepository() + "#" + strconv.Itoa(item().Info.Number) + p.age(item().Info.UpdatedAt, " · ")
				}, MaxLines: 1, Style: core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(p.colors.Muted)},
			}},
		}}
}

// target is a change request the search names that the list does not have, which a press opens.
func (p *pullsPage) target(cx *core.Scope, item func() state.PullTarget) core.Node {
	t := core.Untracked(cx, item)
	text := func() string {
		return locales.PullsOpenNumber(cx, strconv.Itoa(t.Number), t.ShortRepository())
	}
	return motion.Button{TestID: "pulls-open-" + t.ShortRepository() + "-" + strconv.Itoa(t.Number), LabelFunc: text, Disabled: func() bool { return p.pulls.Opening.Get() != "" }, OnPress: func(core.PressEvent) { p.pulls.Open(t) },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 10), Gap: 8, CornerRadius: 10}, Children: []core.Node{
			core.Show{When: func() bool { return p.pulls.Opening.Get() == t.Key() }, Then: func(cx *core.Scope) core.Node {
				return ui.Spinner{Size: 14, LabelFunc: func() string { return locales.PullsLoading(cx) }}
			}, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.GitPullRequest, 14, p.colors.Muted) }},
			core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 13, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(p.colors.Text)},
		}}
}

// pullID names a change request in test IDs.
func pullID(it state.PullRequest) string {
	return it.ShortRepository() + "-" + strconv.Itoa(it.Info.Number)
}

// age is how long ago at was, after sep; "" where the forge does not say.
func (p *pullsPage) age(at time.Time, sep string) string {
	if at.IsZero() {
		return ""
	}
	return sep + shellkit.ShortDuration(max(p.now.Get().Sub(at), 0))
}

func (p *pullsPage) forge(it state.PullRequest) string {
	return protocol.LookupForgeDefinition(cmp.Or(it.Info.Forge, "github")).DisplayName
}

// detail is the selected change request: what it is, what the reviews say, what belongs to it, and what to do with it.
func (p *pullsPage) detail(cx *core.Scope) core.Node {
	colors, pulls := p.colors, p.pulls
	// It keeps its last content while the page leaves it.
	var last state.PullRequest
	current := core.NewMemoFunc(cx, func() state.PullRequest {
		if it, ok := pulls.Current(); ok {
			last = it
		}
		return last
	}, samePull)
	it := current.Get
	info := func() protocol.PullRequestInfo { return it().Info }
	// Nobody has reviewed it is said only once the reviews were read, and never beside a verdict the forge gives without them.
	rounds := func() string {
		d, decision := pulls.Detail.Get(), info().ReviewDecision
		switch n := d.Verdicts(); {
		case n > 0:
			return locales.PullsReviewRounds(cx, n, p.forge(it()))
		case d.Timeline == nil || decision == "approved" || decision == "changes_requested":
			return ""
		}
		return locales.PullsNoReview(cx)
	}
	return core.View{TestID: "pull-detail", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Scroll{TestID: "pull-detail-scroll", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Top: 16, Left: 28, Right: 28, Bottom: 24}, Gap: 12, MaxWidth: core.Pt(820), MinWidth: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
					core.Text{TestID: "pull-detail-meta", ContentFunc: func() string {
						meta := it().Repository + " #" + strconv.Itoa(info().Number) + p.age(info().UpdatedAt, " · ")
						if info().Author != "" {
							meta = info().Author + " · " + meta
						}
						return meta
					}, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
					core.Show{When: func() bool { return pulls.Detail.Get().Loading }, Then: func(cx *core.Scope) core.Node {
						return ui.Spinner{TestID: "pull-detail-loading", Size: 13, LabelFunc: func() string { return locales.PullsLoading(cx) }}
					}},
					motion.IconButton{TestID: "pull-open", Icon: lucide.ExternalLink, Size: 26, IconSize: 14, LabelFunc: func() string { return locales.PullsOpenOn(cx, p.forge(it())) }, OnPress: func() { p.open(cx, current.GetUntracked().Info.URL) }},
				}},
				core.Text{TestID: "pull-detail-title", ContentFunc: func() string { return info().Title }, Selectable: core.SelectableOn, Style: core.Style{FontSize: 21, LineHeight: 28, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(20)}, Children: []core.Node{
					verdictPill(cx, "pull-detail-verdict", info),
					core.Show{When: func() bool { return rounds() != "" }, Then: func(*core.Scope) core.Node {
						return core.Text{TestID: "pull-detail-rounds", ContentFunc: rounds, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Muted)}
					}},
				}},
				core.Show{When: func() bool { return pulls.Detail.Get().Err != "" }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "pull-detail-error", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 10), CornerRadius: 8}, StyleFunc: theme.Filled(colors.Inset), Children: []core.Node{
						core.Text{ContentFunc: func() string { return pulls.Detail.Get().Err }, MaxLines: 4, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Danger)},
						motion.Action{TestID: "pull-detail-retry", TextFunc: func() string { return locales.GitReadRetry(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: pulls.Reload},
					}}
				}},
				p.review(cx),
				p.description(cx, info),
				p.belongings(cx, it),
			}},
		}},
		p.actions(cx, it),
	}}
}

// review quotes the newest review that says something.
func (p *pullsPage) review(cx *core.Scope) core.Node {
	latest := func() protocol.PRTimelineItem { r, _ := p.pulls.Detail.Get().LatestReview(); return r }
	return core.Show{When: func() bool { return latest().Body != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "pull-detail-review", Style: core.Style{Borders: core.Edges{Left: 2}, Padding: core.Edges{Left: 12}}, StyleFunc: func() core.Style {
			return core.Style{BorderColors: core.EdgeColors{Left: p.colors.Border()}}
		}, Children: []core.Node{
			core.Text{ContentFunc: func() string { return latest().Author + ": " + strings.TrimSpace(latest().Body) }, MaxLines: 6, Selectable: core.SelectableOn, Style: core.Style{FontSize: 13, LineHeight: 19}, StyleFunc: theme.Colored(p.colors.Muted)},
		}}
	}}
}

// description is the change request's text, cut while it is long until the user asks for the rest.
func (p *pullsPage) description(cx *core.Scope, info func() protocol.PullRequestInfo) core.Node {
	open := core.NewSignal(cx, false)
	body := func() string { return strings.TrimSpace(info().Body) }
	long := core.NewMemo(cx, func() bool { return len(body()) > 420 || strings.Count(body(), "\n") > 7 })
	return core.Show{When: func() bool { return body() != "" }, Then: func(cx *core.Scope) core.Node {
		text := &core.Ref{}
		motion.Fold(cx, text, open.Get)
		return core.View{Style: core.Style{Gap: 6, AlignItems: core.AlignStretch}, Children: []core.Node{
			core.View{TestID: "pull-detail-body", Ref: text, Style: core.Style{Overflow: core.Hidden}, StyleFunc: func() core.Style {
				if long.Get() && !open.Get() {
					return core.Style{MaxHeight: core.Pt(150)}
				}
				return core.Style{}
			}, Children: []core.Node{
				core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
					reading.Text(cx, p.app, ui.TextView{MarkdownFunc: body, Selectable: true}),
				}},
			}},
			core.Show{When: long.Get, Then: func(cx *core.Scope) core.Node {
				text := func() string {
					if open.Get() {
						return locales.PullsHideDescription(cx)
					}
					return locales.PullsShowDescription(cx)
				}
				return motion.Button{TestID: "pull-detail-more", LabelFunc: text, Expanded: open.Get, OnPress: func(core.PressEvent) { open.Update(func(o bool) bool { return !o }) }, Style: core.Style{AlignSelf: core.AlignStart, Padding: core.Symmetric(2, 4), Margin: core.Edges{Left: -4}, CornerRadius: 5}, Children: []core.Node{
					core.Text{ContentFunc: text, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Accent)},
				}}
			}},
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return core.Text{TestID: "pull-detail-no-body", ContentFunc: func() string { return locales.PullsNoDescription(cx) }, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(p.colors.Faint)}
	}}
}

// pullRow is one line of the card of what belongs to a change request.
type pullRow struct {
	id           string
	icon         func() *core.SVG
	tint         func() core.Color
	title, about func() string
	end          func() string
	expanded     func() bool
	onPress      func()
}

func (p *pullsPage) row(r pullRow) core.Node {
	chevron := core.Node(theme.Icon(lucide.ChevronRight, 14, p.colors.Faint))
	if r.expanded != nil {
		chevron = core.Group{}
	}
	return motion.Button{TestID: r.id, LabelFunc: r.title, HintFunc: r.about, Expanded: r.expanded, OnPress: func(core.PressEvent) { r.onPress() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(9, 14), MinHeight: core.Pt(44)}, Children: []core.Node{
			theme.Icon(r.icon, 16, r.tint),
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1}, Children: []core.Node{
				core.Text{ContentFunc: r.title, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Text)},
				core.Show{When: func() bool { return r.about != nil && r.about() != "" }, Then: func(*core.Scope) core.Node {
					return core.Text{ContentFunc: r.about, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(p.colors.Muted)}
				}},
			}},
			core.Text{ContentFunc: r.end, MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pct(35), FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(p.colors.Muted)},
			chevron,
		}}
}

// belongings are the branch, the sessions that worked on it and the checks.
func (p *pullsPage) belongings(cx *core.Scope, it func() state.PullRequest) core.Node {
	colors := p.colors
	line := func() core.Node {
		return core.View{Style: core.Style{Height: core.Pt(1), Margin: core.Edges{Left: 42}}, StyleFunc: theme.Filled(colors.Line)}
	}
	sessions := func() []protocol.SessionSnapshot {
		list := p.pulls.Sessions(it())
		return list[:min(len(list), pullSessionsShown)]
	}
	return core.View{TestID: "pull-belongings", Style: core.Style{CornerRadius: 12, BorderWidth: 1, Overflow: core.Hidden, Margin: core.Edges{Top: 6}}, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
	}, Children: []core.Node{
		p.row(pullRow{id: "pull-row-branch", icon: lucide.GitPullRequest, tint: colors.Muted, title: func() string { return workspace.ChangeRequestRef(it().Info.Forge, it().Info.Number) }, about: func() string {
			pr := it().Info
			about := pr.HeadBranch + " → " + pr.BaseBranch
			if pr.ChangedFiles > 0 {
				about += " · +" + strconv.Itoa(pr.Additions) + " −" + strconv.Itoa(pr.Deletions) + " · " + locales.PullsFiles(cx, pr.ChangedFiles)
			}
			return about
		}, end: func() string { return it().ShortRepository() }, onPress: func() { p.open(cx, core.Untracked(cx, it).Info.URL) }}),
		core.EachFunc(sessions, func(s protocol.SessionSnapshot) string { return s.ID }, workspace.EqualSessionSnapshot, func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
			id := item().ID
			waits := func() bool { return protocol.SessionNeedsInput(item()) }
			return core.View{Children: []core.Node{line(), core.Show{When: waits, Then: func(cx *core.Scope) core.Node {
				return p.row(pullRow{id: "pull-row-session-" + id, icon: lucide.MessageSquareWarning, tint: func() core.Color { return theme.StatusWarning(cx.Dark()) }, title: func() string { return item().Title }, about: func() string { return locales.PullsSessionWaits(cx) }, end: func() string { return "" }, onPress: func() { p.app.OpenSession(id) }})
			}, Else: func(cx *core.Scope) core.Node {
				return p.row(pullRow{id: "pull-row-session-" + id, icon: lucide.Layers, tint: colors.Muted, title: func() string { return item().Title }, about: func() string {
					return p.workspaceTitle(item().WorkspaceID)
				}, end: func() string {
					if protocol.SessionWorking(item()) {
						return locales.OverviewRunning(cx)
					}
					return p.age(item().UpdatedAt, "")
				}, onPress: func() { p.app.OpenSession(id) }})
			}}}}
		}),
		line(),
		p.checks(cx, it),
	}}
}

func (p *pullsPage) workspaceTitle(id string) string {
	for _, w := range p.app.Workspaces.Get() {
		if w.ID == id {
			return w.Title
		}
	}
	return ""
}

// checks says how far the checks are, and lists them once opened.
func (p *pullsPage) checks(cx *core.Scope, it func() state.PullRequest) core.Node {
	open := core.NewSignal(cx, false)
	list := func() []protocol.CICheck { return it().Info.Checks }
	st := func() state.PRState { pr := it().Info; return state.NewPRState(&pr) }
	color := func(state string) core.Color {
		switch state {
		case "failure":
			return theme.StatusDanger(cx.Dark())
		case "success":
			return theme.StatusSuccess(cx.Dark())
		}
		return theme.StatusWarning(cx.Dark())
	}
	icons := map[string]func() *core.SVG{"failure": lucide.CircleX, "success": lucide.CircleCheck, "pending": lucide.Clock}
	overall := func() string {
		switch s := st(); {
		case s.ChecksFailed > 0:
			return "failure"
		case s.ChecksPending > 0:
			return "pending"
		}
		return "success"
	}
	title := func() string {
		s, total := st(), len(list())
		switch {
		case total == 0:
			return locales.PullsChecksNone(cx)
		case s.ChecksFailed > 0:
			return locales.PullsChecksFailed(cx, strconv.Itoa(s.ChecksFailed), strconv.Itoa(total))
		case s.ChecksPending > 0:
			return locales.PullsChecksRunning(cx, strconv.Itoa(s.ChecksPassed), strconv.Itoa(total))
		}
		return locales.PullsChecksPassed(cx, total)
	}
	return core.Show{When: func() bool { return len(list()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "pull-row-checks", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(9, 14), MinHeight: core.Pt(44)}, Children: []core.Node{
			theme.Icon(lucide.CircleDashed, 16, p.colors.Faint),
			core.Text{ContentFunc: title, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(p.colors.Muted)},
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			p.row(pullRow{id: "pull-row-checks", icon: func() *core.SVG { return icons[overall()]() }, tint: func() core.Color { return color(overall()) }, title: title, end: func() string {
				if open.Get() {
					return locales.PullsCollapse(cx)
				}
				return locales.PullsExpand(cx)
			}, expanded: open.Get, onPress: func() { open.Update(func(o bool) bool { return !o }) }}),
			motion.Reveal{When: open.Get, Then: func(cx *core.Scope) core.Node {
				indexes := func() []int {
					out := make([]int, len(list()))
					for i := range out {
						out[i] = i
					}
					return out
				}
				return core.View{TestID: "pull-checks", Style: core.Style{Padding: core.Edges{Left: 42, Right: 14, Bottom: 8}}, Children: []core.Node{
					// Two checks can share a name, so they are told apart by their place.
					core.Each(indexes, func(i int) int { return i }, func(cx *core.Scope, item func() int, _ func() int) core.Node {
						i := item()
						check := func() protocol.CICheck {
							if l := list(); i < len(l) {
								return l[i]
							}
							return protocol.CICheck{}
						}
						return motion.Button{TestID: "pull-check-" + strconv.Itoa(i), LabelFunc: func() string { return check().Name }, Disabled: func() bool { return check().URL == "" }, OnPress: func(core.PressEvent) { p.open(cx, core.Untracked(cx, check).URL) },
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(5, 6), CornerRadius: 6}, Children: []core.Node{
								theme.Icon(func() *core.SVG { return icons[state.CheckState(check())]() }, 13, func() core.Color { return color(state.CheckState(check())) }),
								core.Text{ContentFunc: func() string { return check().Name }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(p.colors.Text)},
							}}
					}),
				}}
			}},
		}}
	}}
}

func (p *pullsPage) open(cx *core.Scope, url string) {
	if url != "" {
		cx.OpenURL(url, nil)
	}
}

// blockText says why a change request cannot be merged.
func (p *pullsPage) blockText(cx *core.Scope, it state.PullRequest) string {
	switch it.Block() {
	case state.PullBlockClosed:
		return locales.PullsBlockClosed(cx)
	case state.PullBlockDraft:
		return locales.PullsBlockDraft(cx)
	case state.PullBlockConflict:
		return locales.PullsBlockConflict(cx, it.Info.BaseBranch)
	case state.PullBlockChanges:
		return locales.PullsBlockChanges(cx)
	case state.PullBlockReview:
		return locales.PullsBlockReview(cx)
	case state.PullBlockChecks:
		return locales.PullsBlockChecks(cx)
	case state.PullBlockBehind:
		return locales.PullsBlockBehind(cx, it.Info.BaseBranch)
	case state.PullBlockForge:
		return locales.PullsBlockForge(cx, p.forge(it))
	case state.PullBlockUnknown:
		return locales.PullsBlockUnknown(cx, p.forge(it))
	}
	return ""
}

func methodName(cx *core.Scope, method string) string {
	switch method {
	case protocol.MergeMethodMerge:
		return locales.ShipMethodMerge(cx)
	case protocol.MergeMethodRebase:
		return locales.ShipMethodRebase(cx)
	}
	return locales.ShipMethodSquash(cx)
}

func autoMergeName(cx *core.Scope, method string) string {
	switch method {
	case protocol.MergeMethodMerge:
		return locales.GitAutoMergeCommit(cx)
	case protocol.MergeMethodRebase:
		return locales.GitAutoMergeRebase(cx)
	}
	return locales.GitAutoMergeSquash(cx)
}

// actions is the bar at the foot: merge, request changes, review again, how to merge, and the rest.
func (p *pullsPage) actions(cx *core.Scope, it func() state.PullRequest) core.Node {
	colors, pulls := p.colors, p.pulls
	busy := func() bool { return pulls.Acting.Get() != "" }
	blocked := func() bool { return it().Block() != state.PullBlockNone }
	action := func(id, key string, text func() string, main bool, off func() bool, run func()) core.Node {
		face := func() (fill, ink core.Color) {
			if main && !off() {
				fill = theme.StatusSuccess(cx.Dark())
				return fill, legibleOn(fill)
			}
			return colors.Surface(), colors.Text()
		}
		return motion.Button{TestID: id, LabelFunc: text, Disabled: off, OnPress: func(core.PressEvent) { run() },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Height: core.Pt(32), Padding: core.Edges{Left: 8, Right: 14}, CornerRadius: 16, BorderWidth: 1, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				fill, ink := face()
				s := core.Style{Background: fill, Color: ink, BorderColor: colors.Line()}
				if off() {
					s.Opacity = core.Alpha(0.5)
				}
				return s
			}, Children: []core.Node{
				core.Text{Content: key, Style: core.Style{FontSize: 11, FontWeight: ui.Medium, Padding: core.Symmetric(1, 6), CornerRadius: 5}, StyleFunc: func() core.Style {
					_, ink := face()
					return core.Style{Background: ink.WithAlpha(0.12)}
				}},
				core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold}},
			}}
	}
	item := func() state.PullRequest { return core.Untracked(cx, it) }
	return core.View{TestID: "pull-actions", Style: core.Style{Borders: core.Edges{Top: 1}, Padding: core.Symmetric(10, 12), Gap: 8, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}, Background: colors.Background()}
	}, Children: []core.Node{
		core.Show{When: blocked, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				theme.Icon(lucide.TriangleAlert, 13, func() core.Color { return theme.TextWarning(cx.Dark()) }),
				core.Text{TestID: "pull-block", ContentFunc: func() string { return p.blockText(cx, it()) }, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style { return core.Style{Color: theme.TextWarning(cx.Dark())} }},
			}}
		}},
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			action("pull-merge", "1", func() string { return locales.ShipMerge(cx) }, true, func() bool { return busy() || blocked() }, func() { p.ask(pullMerge, item()) }),
			action("pull-request-changes", "2", func() string { return locales.PullsRequestChanges(cx) }, false, busy, func() { p.ask(pullChanges, item()) }),
			action("pull-review-again", "3", func() string { return locales.PullsReviewAgain(cx) }, false, busy, func() { pulls.ReviewAgain(item()) }),
			p.methods(cx),
			core.View{Style: core.Style{FlexGrow: 1}},
			p.more(cx, it, busy),
		}},
	}}
}

// methods is how a merge is made, as the workspace's own Merge remembers it.
func (p *pullsPage) methods(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	children := make([]core.Node, 0, len(workspace.ShipMergeMethods))
	for _, m := range workspace.ShipMergeMethods {
		children = append(children, motion.MenuItem{TestID: "pull-method-" + m, TextFunc: func() string { return methodName(cx, m) }, Checked: func() bool { return p.app.MergeMethod.Get() == m }, OnSelect: func() {
			open.Set(false)
			_ = p.app.MergeMethod.Set(m)
		}})
	}
	return motion.Menu{TestID: "pull-method", Open: open.Get, OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) }, LabelFunc: func() string { return locales.ShipMergeMethod(cx) + ": " + methodName(cx, p.app.MergeMethod.Get()) }, Placement: core.PlaceTop, Children: children,
		Face: p.menuFace(func() string { return methodName(cx, p.app.MergeMethod.Get()) }, true)}
}

func (p *pullsPage) menuFace(text func() string, chevron bool) core.Node {
	children := []core.Node{core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Text)}}
	if chevron {
		children = append(children, theme.Icon(lucide.ChevronDown, 13, p.colors.Muted))
	}
	return motion.MenuFace{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(32), Padding: core.Symmetric(0, 12), CornerRadius: 16, BorderWidth: 1}, StyleFunc: func() core.Style {
		return core.Style{Background: p.colors.Surface(), BorderColor: p.colors.Line()}
	}, Children: children}
}

func (p *pullsPage) more(cx *core.Scope, it func() state.PullRequest, busy func() bool) core.Node {
	open := core.NewSignal(cx, false)
	item := func(id string, icon func() *core.SVG, text func() string, off func() bool, run func(state.PullRequest)) core.Node {
		return motion.MenuItem{TestID: id, Icon: icon, TextFunc: text, Disabled: off, OnSelect: func() {
			open.Set(false)
			run(core.Untracked(cx, it))
		}}
	}
	text := func() string { return locales.PullsMore(cx) }
	return motion.Menu{TestID: "pull-more", Open: open.Get, OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) }, LabelFunc: text, Placement: core.PlaceTop, Align: core.AlignEnd, Face: p.menuFace(text, false), Children: []core.Node{
		item("pull-approve", lucide.Check, func() string { return locales.GitPRReviewEventApprove(cx) }, busy, func(it state.PullRequest) { p.ask(pullApprove, it) }),
		// The forge merges by itself what only waits for its rules.
		core.Show{When: func() bool { return it().Info.AutoMerge }, Then: func(cx *core.Scope) core.Node {
			return item("pull-auto-merge-off", lucide.CircleOff, func() string { return locales.GitAutoMergeDisable(cx) }, busy, func(it state.PullRequest) { p.pulls.SetAutoMerge(it, false, "") })
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool {
				switch it().Block() {
				case state.PullBlockForge, state.PullBlockReview, state.PullBlockBehind:
					return true
				}
				return false
			}, Then: func(cx *core.Scope) core.Node {
				return item("pull-auto-merge", lucide.GitMerge, func() string { return autoMergeName(cx, p.app.MergeMethod.Get()) }, busy, func(it state.PullRequest) {
					p.pulls.SetAutoMerge(it, true, p.app.MergeMethod.GetUntracked())
				})
			}}
		}},
		ui.MenuSeparator{},
		item("pull-open-forge", lucide.ExternalLink, func() string { return locales.PullsOpenOn(cx, p.forge(it())) }, nil, func(it state.PullRequest) { p.open(cx, it.Info.URL) }),
		item("pull-copy-link", lucide.Link, func() string { return locales.PullsCopyLink(cx) }, nil, func(it state.PullRequest) {
			cx.SetClipboard(it.Info.URL)
			p.app.NotifyInfo(locales.PullsLinkCopied(cx))
		}),
	}}
}

// questions are what the page asks before the forge hears of anything.
func (p *pullsPage) questions(cx *core.Scope) core.Node {
	is := func(step pullStep) func() bool { return func() bool { return p.step.Get() == step } }
	end := func() { p.step.Set("") }
	changed := func(open bool, _ base.Reason) {
		if !open {
			end()
		}
	}
	ref := func() string {
		it := p.asked.Get()
		return workspace.ChangeRequestRef(it.Info.Forge, it.Info.Number)
	}
	cancel := ui.AlertAction{TestID: "pull-question-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: end}
	posted := func() string { return locales.PullsRequestDetail(cx, p.forge(p.asked.Get())) }
	send := func() {
		body := strings.TrimSpace(p.text.GetUntracked())
		if body == "" || p.pulls.Acting.GetUntracked() != "" {
			return
		}
		// The text stays until the forge has it.
		p.pulls.Review(p.asked.GetUntracked(), protocol.PRReviewRequestChanges, body, end)
	}
	return core.Group{
		motion.AlertDialog{TestID: "pull-merge-confirm", Open: is(pullMerge), OnOpenChange: changed, TitleFunc: func() string { return locales.PullsMergeTitle(cx, ref()) }, DescriptionFunc: func() string {
			it := p.asked.Get()
			text := locales.PullsMergeText(cx, it.Info.Title, it.Info.BaseBranch, methodName(cx, p.app.MergeMethod.Get()))
			if n := state.NewPRState(&it.Info).ChecksPending; n > 0 {
				text += "\n" + locales.PullsMergePending(cx, n)
			}
			return text
		}, Actions: []ui.AlertAction{cancel, {TestID: "pull-merge-run", TextFunc: func() string { return locales.ShipMerge(cx) }, Variant: ui.ButtonPrimary, Default: true, OnPress: func() {
			end()
			p.pulls.Merge(p.asked.GetUntracked(), p.app.MergeMethod.GetUntracked())
		}}}},
		motion.AlertDialog{TestID: "pull-approve-confirm", Open: is(pullApprove), OnOpenChange: changed, TitleFunc: func() string { return locales.PullsApproveTitle(cx, ref()) }, DescriptionFunc: posted, Actions: []ui.AlertAction{cancel, {TestID: "pull-approve-run", TextFunc: func() string { return locales.GitPRReviewEventApprove(cx) }, Variant: ui.ButtonPrimary, Default: true, OnPress: func() {
			end()
			p.pulls.Review(p.asked.GetUntracked(), protocol.PRReviewApprove, "", func() {})
		}}}},
		motion.Dialog{TestID: "pull-changes", Open: is(pullChanges), OnOpenChange: changed, OnConfirm: send, TitleFunc: func() string { return locales.PullsRequestTitle(cx, ref()) }, DescriptionFunc: posted, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(420), MaxWidth: core.Pct(100)}, Children: []core.Node{
				motion.Input{TestID: "pull-changes-text", Multiline: true, AutoFocus: true, Value: p.text.Get, OnChange: p.text.Set, LabelFunc: func() string { return locales.PullsRequestHint(cx) }, PlaceholderFunc: func() string { return locales.PullsRequestHint(cx) }, Style: core.Style{MinHeight: core.Pt(110)}},
			}},
		}, Footer: []core.Node{
			motion.Action{TestID: "pull-changes-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonSecondary, OnPress: end},
			motion.Action{TestID: "pull-changes-send", TextFunc: func() string { return locales.PullsRequestSend(cx) }, Variant: ui.ButtonDanger, Busy: func() bool { return p.pulls.Acting.Get() != "" }, Disabled: func() bool { return strings.TrimSpace(p.text.Get()) == "" }, OnPress: send},
		}},
	}
}
