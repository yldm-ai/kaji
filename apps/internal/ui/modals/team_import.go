package modals

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// teamImportDialog imports repositories from one authorized GitHub organization. Organizations and repositories come from the live GitHub account.
func teamImportDialog(cx *core.Scope, app *state.AppState) core.Node {
	open := app.Shell.TeamImportOpen
	github := newGitHubImport(cx, app, open.Get)
	organization := github.Owner
	selected := core.NewSignalFunc(cx, map[string]bool(nil), nil)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	wasOpen := false
	cx.Effect(func() {
		showing := open.Get()
		cx.Untrack(func() {
			if showing && !wasOpen {
				organization.Set("")
				selected.Set(nil)
				errText.Set("")
				github.Clear()
			}
			wasOpen = showing
		})
	})

	organizations := func() []string {
		// The daemon counts all repositories, of which the list has only the last ones. An older one does not tell.
		if owners := github.Repos().Owners; len(owners) > 0 {
			out := make([]string, len(owners))
			for i, o := range owners {
				out[i] = o.Login
			}
			return out
		}
		seen := make(map[string]bool)
		var out []string
		for _, repo := range github.Repos().Repos {
			owner, _, ok := strings.Cut(repo.FullName, "/")
			if ok && owner != "" && !seen[owner] {
				seen[owner] = true
				out = append(out, owner)
			}
		}
		slices.Sort(out)
		return out
	}
	repositories := func() []protocol.ForgeRepoSummary {
		org := organization.Get()
		if org == "" {
			return nil
		}
		prefix := org + "/"
		var out []protocol.ForgeRepoSummary
		for _, repo := range github.Repos().Repos {
			if strings.HasPrefix(repo.FullName, prefix) {
				out = append(out, repo)
			}
		}
		return out
	}
	selectedRepos := func() []protocol.ForgeRepoSummary {
		chosen := selected.Get()
		var out []protocol.ForgeRepoSummary
		for _, repo := range repositories() {
			if chosen[repo.FullName] {
				out = append(out, repo)
			}
		}
		return out
	}
	choose := func(org string) {
		organization.Set(org)
		selected.Set(nil)
		errText.Set("")
	}
	back := func() {
		organization.Set("")
		selected.Set(nil)
		errText.Set("")
	}
	toggle := func(repo protocol.ForgeRepoSummary) {
		next := make(map[string]bool, len(selected.Get())+1)
		for name, on := range selected.Get() {
			next[name] = on
		}
		if next[repo.FullName] {
			delete(next, repo.FullName)
		} else {
			next[repo.FullName] = true
		}
		selected.Set(next)
		errText.Set("")
	}
	close := func() {
		if !busy.GetUntracked() {
			open.Set(false)
		}
	}
	importSelected := func() {
		if busy.GetUntracked() {
			return
		}
		repos := append([]protocol.ForgeRepoSummary(nil), selectedRepos()...)
		if len(repos) == 0 {
			errText.Set(locales.ShellGithubPick(cx))
			return
		}
		busy.Set(true)
		errText.Set("")
		host := app.ActiveHostID.GetUntracked()
		var failed, reasons []string
		fail := func(repo protocol.ForgeRepoSummary, reason string) {
			failed = append(failed, repo.FullName)
			if reason != "" && !slices.Contains(reasons, reason) {
				reasons = append(reasons, reason)
			}
		}
		var next func()
		next = func() {
			// The rest belongs to the computer that the import began on.
			if app.ActiveHostID.GetUntracked() != host {
				for _, repo := range repos {
					fail(repo, locales.DaemonNotConnected(cx))
				}
				repos = nil
			}
			if len(repos) == 0 {
				busy.Set(false)
				if len(failed) > 0 {
					// The next try takes only what is missing.
					left := make(map[string]bool, len(failed))
					for _, name := range failed {
						left[name] = true
					}
					selected.Set(left)
					errText.Set(strings.Join(append([]string{locales.TeamImportFailed(cx, len(failed), strings.Join(failed, ", "))}, reasons...), "\n"))
					return
				}
				app.RefreshAll()
				open.Set(false)
				return
			}
			repo := repos[0]
			repos = repos[1:]
			address := cmp.Or(repo.CloneURL, repo.FullName)
			app.Shell.ImportProject(address, func() bool { return open.GetUntracked() }, func(err error) {
				if err != nil {
					fail(repo, app.UserError(err))
				}
				next()
			})
		}
		next()
	}
	form := formdata.TeamImportForm{
		Github: github, Organization: organization, Organizations: organizations, Repositories: repositories, Selected: selectedRepos,
		Toggle: toggle, Choose: choose, Back: back, Import: importSelected, Close: close, Busy: busy.Get, Error: errText.Get,
	}
	if s := sheetViews.Use(cx); s != nil && s.TeamImport != nil {
		return s.TeamImport(cx, app, form)
	}
	colors := ui.ColorsOf(cx)
	return motion.Dialog{
		TestID:    "team-import-dialog",
		Open:      open.Get,
		TitleFunc: func() string { return locales.TeamImportTitle(cx) },
		OnOpenChange: func(show bool, _ base.Reason) {
			if !show && !busy.GetUntracked() {
				open.Set(false)
			}
		},
		Children: []core.Node{teamImportBody(cx, app, form, colors)},
		Footer: []core.Node{
			motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonSecondary, Disabled: busy.Get, OnPress: close},
			motion.Action{TestID: "team-import-submit", TextFunc: func() string { return locales.TeamImportSubmit(cx, len(selectedRepos())) }, Icon: lucide.Download, Variant: ui.ButtonPrimary, Busy: busy.Get, Disabled: func() bool { return len(selectedRepos()) == 0 || organization.Get() == "" }, OnPress: importSelected},
		},
	}
}

func teamImportBody(cx *core.Scope, app *state.AppState, f formdata.TeamImportForm, colors ui.Colors) core.Node {
	g := f.Github
	note := func(text func() string) core.Node { return theme.Textf(text, 12.5, ui.Regular, colors.Muted) }
	return core.View{TestID: "team-import-body", Style: core.Style{Gap: 12, MinWidth: core.Pt(0)}, Children: []core.Node{
		g.States(func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Muted}}}
		}, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				note(func() string { return locales.TeamImportConnect(cx) }),
				core.Show{When: g.NeedsClientID, Then: func(cx *core.Scope) core.Node {
					return motion.Input{TestID: "team-import-client-id", Value: g.ClientID.Get, OnChange: g.ClientID.Set, PlaceholderFunc: func() string { return locales.ShellGithubClientId(cx) }, LabelFunc: func() string { return locales.ShellGithubClientId(cx) }}
				}},
				motion.Action{TestID: "team-import-connect", Icon: lucide.LogIn, TextFunc: func() string { return locales.ShellGithubSignIn(cx) }, Variant: ui.ButtonPrimary, Busy: g.Busy.Get, Disabled: func() bool { return !g.CanSignIn() }, OnPress: g.SignIn},
			}}
		}, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				note(func() string { return locales.ShellGithubCode(cx) }),
				core.Text{TestID: "team-import-code", ContentFunc: g.UserCode, Selectable: core.SelectableOn, Style: core.Style{FontSize: 26, FontFamily: ui.Mono, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
					motion.Action{TestID: "team-import-open-github", Icon: lucide.ExternalLink, TextFunc: func() string { return locales.ShellGithubCopyOpen(cx) }, Variant: ui.ButtonPrimary, OnPress: g.OpenGitHub},
					motion.Action{TestID: "team-import-cancel", TextFunc: func() string { return locales.ShellGithubCancel(cx) }, Variant: ui.ButtonOutline, OnPress: g.Cancel},
				}},
			}}
		}, func(cx *core.Scope) core.Node {
			return teamImportSelection(cx, f, colors)
		}),
		core.Show{When: func() bool { return g.Problem() != "" }, Then: func(cx *core.Scope) core.Node { return theme.Textf(g.Problem, 12, ui.Regular, colors.Danger) }},
		core.Show{When: g.CanRetry, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{motion.Action{TestID: "team-import-retry", TextFunc: func() string { return locales.PhSettingsRetry(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: g.Retry}}}
		}},
		core.Show{When: func() bool { return f.Error() != "" }, Then: func(cx *core.Scope) core.Node { return theme.Textf(f.Error, 12, ui.Regular, colors.Danger) }},
	}}
}

// teamImportSelection shows the organizations until one is chosen, and then its repositories.
func teamImportSelection(cx *core.Scope, f formdata.TeamImportForm, colors ui.Colors) core.Node {
	// The dialog keeps its height while the list changes.
	list := func(rows ...core.Node) core.Node {
		return core.Scroll{StyleFunc: func() core.Style {
			return core.Style{Height: core.Pt(min(320, max(96, cx.Env().Window().Height-360))), MinHeight: core.Pt(0)}
		}, Children: []core.Node{core.View{Style: core.Style{Gap: 8}, Children: rows}}}
	}
	organizations := func(cx *core.Scope) core.Node {
		return core.View{TestID: "team-import-organizations", Style: core.Style{Gap: 8}, Children: []core.Node{
			theme.Textf(func() string { return locales.TeamImportPick(cx) }, 15, ui.Semibold, colors.Text),
			theme.Textf(func() string { return locales.TeamImportPickHint(cx) }, 12.5, ui.Regular, colors.Muted),
			core.Show{When: func() bool { return !f.Github.Repos().Loaded }, Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 18, Tint: colors.Muted} }},
			list(core.Each(f.Organizations, func(org string) string { return org }, func(cx *core.Scope, org func() string, _ func() int) core.Node {
				name := core.Untracked(cx, org)
				return motion.Button{TestID: "team-import-org-" + name, LabelFunc: org, OnPress: func(core.PressEvent) { f.Choose(name) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), CornerRadius: 10, BorderWidth: 1}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} }, Children: []core.Node{core.Text{ContentFunc: org, Style: core.Style{FontSize: 14}, StyleFunc: theme.Colored(colors.Text)}, theme.Icon(lucide.ChevronRight, 16, colors.Muted)}}
			})),
			core.Show{When: func() bool {
				return f.Github.Repos().Loaded && f.Github.Repos().Err == nil && len(f.Organizations()) == 0
			}, Then: func(cx *core.Scope) core.Node {
				return theme.Textf(func() string { return locales.TeamImportNone(cx) }, 12.5, ui.Regular, colors.Muted)
			}},
		}}
	}
	repositories := func(cx *core.Scope) core.Node {
		return core.View{TestID: "team-import-repositories", Style: core.Style{Gap: 8}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				motion.IconButton{TestID: "team-import-org-back", Icon: lucide.ArrowLeft, Size: 28, LabelFunc: func() string { return locales.TeamImportBack(cx) }, OnPress: f.Back},
				theme.Textf(func() string { return f.Organization.Get() }, 15, ui.Semibold, colors.Text),
			}},
			theme.Textf(func() string { return locales.TeamImportRepositories(cx) }, 12.5, ui.Regular, colors.Muted),
			list(core.Each(f.Repositories, func(repo protocol.ForgeRepoSummary) string { return repo.FullName }, func(cx *core.Scope, repo func() protocol.ForgeRepoSummary, _ func() int) core.Node {
				r := core.Untracked(cx, repo)
				chosen := func() bool {
					return slices.ContainsFunc(f.Selected(), func(item protocol.ForgeRepoSummary) bool { return item.FullName == r.FullName })
				}
				return base.Button{
					TestID:    "team-import-repo-" + r.FullName,
					LabelFunc: func() string { return r.FullName },
					Selected:  chosen,
					OnPress:   func(core.PressEvent) { f.Toggle(r) },
					Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 10), CornerRadius: 8, BorderWidth: 1},
					StyleFunc: func() core.Style {
						if chosen() {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()}
						}
						return core.Style{BorderColor: colors.Line()}
					},
					Children: []core.Node{
						theme.Icon(lucide.GitBranch, 14, colors.Muted),
						core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
							core.Text{ContentFunc: func() string { return r.FullName }, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Text)},
							core.Show{When: func() bool { return r.Description != "" }, Then: func(cx *core.Scope) core.Node {
								return core.Text{ContentFunc: func() string { return r.Description }, MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Faint)}
							}},
						}},
						core.Show{When: chosen, Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Check, 16, colors.Accent) }},
					},
				}
			})),
		}}
	}
	return core.Show{When: func() bool { return f.Organization.Get() == "" }, Then: organizations, Else: repositories}
}
