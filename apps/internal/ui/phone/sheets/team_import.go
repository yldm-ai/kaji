package sheets

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TeamImportSheet is the phone version of the GitHub organization import flow.
func TeamImportSheet(cx *core.Scope, app *state.AppState, f formdata.TeamImportForm) core.Node {
	g := f.Github
	colors := phone.ColorsOf(cx)
	note := func(text func() string) core.Node { return phone.Label(text, phone.TypeBody, colors.Muted, 0) }
	body := g.States(func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 22, LineWidth: 2, Tint: colors.Muted}}}
	}, func(cx *core.Scope) core.Node {
		children := []core.Node{sheetPart(note(func() string { return locales.TeamImportConnect(cx) }))}
		if g.NeedsClientID() {
			children = append(children, sheetPart(phone.Field{TestID: "team-import-client-id", Mono: true, Value: g.ClientID.Get, OnChange: g.ClientID.Set, Placeholder: func() string { return locales.ShellGithubClientId(cx) }}))
		}
		children = append(children, sheetEnd(phone.Button{TestID: "team-import-connect", Kind: phone.Primary, Text: func() string { return locales.ShellGithubSignIn(cx) }, Busy: g.Busy.Get, Disabled: func() bool { return !g.CanSignIn() }, OnPress: g.SignIn}))
		return core.View{Style: core.Style{Gap: 8}, Children: children}
	}, func(cx *core.Scope) core.Node {
		return core.Group{
			sheetPart(note(func() string { return locales.ShellGithubCode(cx) })),
			sheetPart(core.Text{TestID: "team-import-code", ContentFunc: g.UserCode, Selectable: core.SelectableOn, Style: core.Style{FontSize: 28, FontFamily: ui.Mono, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)}),
			sheetEnd(
				phone.Button{TestID: "team-import-open-github", Kind: phone.Primary, Text: func() string { return locales.ShellGithubCopyOpen(cx) }, OnPress: g.OpenGitHub},
				phone.Button{TestID: "team-import-cancel", Text: func() string { return locales.ShellGithubCancel(cx) }, OnPress: g.Cancel},
			),
		}
	}, func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return f.Organization.Get() == "" }, Then: func(cx *core.Scope) core.Node {
			return organizationStep(cx, f, colors)
		}, Else: func(cx *core.Scope) core.Node {
			return repositoryStep(cx, f, colors)
		}}
	})
	return phone.Sheet{TestID: "team-import-dialog", Open: app.Shell.TeamImportOpen.Get, OnClose: f.Close, Title: func() string { return locales.TeamImportTitle(cx) }, Children: []core.Node{
		body,
		sheetError(cx, func() string {
			if f.Error() != "" {
				return f.Error()
			}
			return g.Problem()
		}),
		core.Show{When: g.CanRetry, Then: func(cx *core.Scope) core.Node {
			return sheetEnd(phone.Button{TestID: "team-import-retry", Text: func() string { return locales.PhSettingsRetry(cx) }, OnPress: g.Retry})
		}},
	}}
}

func organizationStep(cx *core.Scope, f formdata.TeamImportForm, colors phone.Colors) core.Node {
	return core.Group{
		sheetPart(phone.Label(func() string { return locales.TeamImportPick(cx) }, phone.TypeSection, colors.Text, 1)),
		sheetPart(phone.Label(func() string { return locales.TeamImportPickHint(cx) }, phone.TypeBody, colors.Muted, 0)),
		core.Each(f.Organizations, func(org string) string { return org }, func(cx *core.Scope, org func() string, _ func() int) core.Node {
			return core.Group{
				choiceRow(cx, "team-import-org-"+org(), theme.Icon(lucide.Building, 21, colors.Muted), org, func() string { return locales.TeamImportOrganization(cx) }, phone.TypeMeta, nil, func() { f.Choose(org()) }),
				phone.Hairline(cx, phone.Inset),
			}
		}),
		core.Show{When: func() bool {
			return f.Github.Repos().Loaded && f.Github.Repos().Err == nil && len(f.Organizations()) == 0
		}, Then: func(cx *core.Scope) core.Node {
			return phone.Label(func() string { return locales.TeamImportNone(cx) }, phone.TypeBody, colors.Muted, 2)
		}},
	}
}

func repositoryStep(cx *core.Scope, f formdata.TeamImportForm, colors phone.Colors) core.Node {
	return core.Group{
		sheetPart(phone.ActionRow{TestID: "team-import-org-back", Icon: lucide.ArrowLeft, Text: func() string { return locales.TeamImportBack(cx) }, OnPress: f.Back}),
		sheetPart(phone.Label(func() string { return f.Organization.Get() }, phone.TypeSection, colors.Text, 1)),
		sheetPart(phone.Label(func() string { return locales.TeamImportRepositories(cx) }, phone.TypeBody, colors.Muted, 0)),
		core.Each(f.Repositories, func(repo protocol.ForgeRepoSummary) string { return repo.FullName }, func(cx *core.Scope, repo func() protocol.ForgeRepoSummary, _ func() int) core.Node {
			r := core.Untracked(cx, repo)
			chosen := func() bool {
				return slices.ContainsFunc(f.Selected(), func(item protocol.ForgeRepoSummary) bool { return item.FullName == r.FullName })
			}
			return core.Group{
				checkRow(cx, "team-import-repo-"+r.FullName, theme.Icon(lucide.GitBranch, 21, colors.Muted), func() string { return r.FullName }, func() string { return r.Description }, phone.TypeMeta, chosen, func(bool) { f.Toggle(r) }),
				phone.Hairline(cx, phone.Inset),
			}
		}),
		sheetEnd(phone.Button{TestID: "team-import-submit", Kind: phone.Primary, Text: func() string { return locales.TeamImportSubmit(cx, len(f.Selected())) }, Busy: f.Busy, Disabled: func() bool { return len(f.Selected()) == 0 || f.Busy() }, OnPress: f.Import}),
	}
}
