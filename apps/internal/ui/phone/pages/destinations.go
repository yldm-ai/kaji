package pages

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens/settingsdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var destinationLook = screens.PageLook{
	// Also on a tablet: there the page has one of two columns, and its tabs, rows and keys are those of the pages around it. What only the window's width tells would also change under a page that is built once.
	Compact: func(*core.Scope) bool { return true },
	Touch: func(cx *core.Scope) bool {
		idiom := cx.Env().Idiom()
		return idiom == core.IdiomPhone || idiom == core.IdiomTablet
	},
	Line:   phoneLine,
	Pushed: phone.Pushed, Push: phone.PushPage, Header: phone.PageHeader, Back: phone.Back,
	Section: phone.TypeSection, Inset: phone.Inset, Radius: phone.RadiusCard, Width: phone.MaxWidth,
	BoardCard: phone.Rounded(phone.RadiusCard),
	Settings: func(cx *core.Scope, app *state.AppState) core.Node {
		return prefsui.SettingsList(cx, app, screens.SettingsSectionInfo)
	},
	Host: func(cx *core.Scope, app *state.AppState, hostIdx *settingsdata.HostListIndex, item func() state.HostEntry) core.Node {
		h := item()
		return prefsui.SettingsHostRow(cx, app, hostIdx, "settings-hosts-"+h.ID, item, true, func() { prefsui.SettingsOpenDetail(app, prefsui.SettingsHostPage+h.ID) })
	},
	Provider: prefsui.ProviderPhoneRow,
	Dismiss: func(label func() string, dismiss func()) core.Node {
		return phone.IconButton{TestID: "cloudflare-notice-close", Icon: lucide.X, Size: 20, Label: label, OnPress: dismiss}
	},
	Status: func(cx *core.Scope, label func() string) core.Node {
		return phone.Label(label, phone.TypeMeta, ui.ColorsOf(cx).Muted, 1)
	},
	AddProject: func(cx *core.Scope, openAddProject func(string)) core.Node {
		return prefsui.PhoneMenu(cx, "projects-header-add", lucide.Plus, func() string { return locales.ProjectsAdd(cx) }, func(closeThen func(func()) func()) []core.Node {
			return []core.Node{
				motion.MenuItem{TestID: "projects-add-folder-item", Icon: lucide.FolderPlus, TextFunc: func() string { return locales.ProjectsAdd(cx) }, OnSelect: closeThen(func() { openAddProject(state.AddProjectFolder) })},
				motion.MenuItem{TestID: "projects-clone-item", Icon: lucide.GitBranch, TextFunc: func() string { return locales.ProjectsCloneGitHub(cx) }, OnSelect: closeThen(func() { openAddProject(state.AddProjectClone) })},
			}
		})
	},
	Projects: func(cx *core.Scope, app *state.AppState) core.Node {
		detailOpen := app.Shell.DetailOpen
		return phone.Column("archive-shelf", core.EachFunc(app.Projects.Get, func(p protocol.Project) string { return p.ID }, state.EqualProject, func(cx *core.Scope, item func() protocol.Project, _ func() int) core.Node {
			return phone.Lined(cx, phone.Row{
				TestID: "projects-row-" + item().ID,
				Avatar: phone.Avatar{Name: func() string { return item().Name }, Logo: lucide.Folder},
				Title:  func() string { return item().Name },
				Detail: func() string { return companydata.ProjectPlace(item().Path) }, DetailMono: true,
				OnPress: func() {
					app.SelectedProjID.Set(item().ID)
					detailOpen.Set(true)
				},
			})
		}))
	},
	Tabs: func(cx *core.Scope, testID string, options func() []ui.Option[string], tab *core.Signal[string], trailing core.Node) core.Node {
		children := []core.Node{phone.TabStrip(cx, testID, options, tab.Get, tab.Set)}
		if trailing != nil {
			children = append(children, core.View{Style: core.Style{AlignItems: core.AlignStart}, Children: []core.Node{trailing}})
		}
		return core.View{Style: core.Style{Gap: 12, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter, Padding: core.Symmetric(8, phone.Inset), FlexShrink: core.NoShrink}, Children: children}
	},
	Empty: func(cx *core.Scope, text func() string, action core.Node) core.Node {
		children := []core.Node{phone.Label(text, phone.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter}), phone.ColorsOf(cx).Muted, 0)}
		if action != nil {
			children = append(children, action)
		}
		return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(32), Gap: 12}, Children: children}
	},
	Counter: func(cx *core.Scope, label, val func() string, accent func() core.Color, homeSection string) (core.Style, []core.Node) {
		colors := ui.ColorsOf(cx)
		style := core.Style{Width: core.Pct(33), MinHeight: core.Pt(phone.Target), Gap: 1, Padding: core.Edges{Top: 6, Right: 8, Bottom: 6}}

		children := []core.Node{
			phone.Label(val, phone.TypePerson, func() core.Color {
				switch {
				case val() == "0":
					return colors.Faint()
				case homeSection == state.HomeNeedsYou:
					return accent()
				}
				return colors.Text()
			}, 1),
			phone.Label(label, phone.TypeMeta, colors.Muted, 2),
		}
		return style, children
	},
	FleetMode: func(cx *core.Scope, app *state.AppState) core.Node {
		label := map[string]func() string{"lanes": func() string { return locales.FleetViewLanes(cx) }, "kanban": func() string { return locales.FleetViewKanban(cx) }}
		return phone.Segments(cx, "fleet-tab-", []string{"lanes", "kanban"}, func(v string) string { return label[v]() }, func(v string) string { return v }, app.FleetViewMode.Get, app.FleetViewMode.Set)
	},
	Cleanup: func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{Margin: core.Symmetric(0, -phone.Inset)}, Children: []core.Node{
			phone.Hairline(cx, phone.Inset),
			phone.ActionRow{TestID: "fleet-open-cleanup", Icon: lucide.BrushCleaning, Text: func() string { return locales.FleetViewCleanup(cx) }, Push: true, OnPress: func() { app.OpenProjects(state.ProjectsTabCleanup) }},
			phone.Hairline(cx, phone.Inset),
		}}
	},
}

// UseDestinations installs the navigation and controls for pages opened by this shell.
func UseDestinations(cx *core.Scope) { screens.Pages.Provide(cx, &destinationLook) }

// phoneLine is a row of a phone's list inside a page's side padding, whose hairline runs to the page's edge.
func phoneLine(cx *core.Scope, pad core.Points) core.Style {
	return core.Style{Margin: core.Edges{Right: -16}, Padding: core.Edges{Top: pad, Right: 16, Bottom: pad}, Borders: core.Edges{Bottom: 1}, BorderColors: core.EdgeColors{Bottom: ui.ColorsOf(cx).Line()}}
}
