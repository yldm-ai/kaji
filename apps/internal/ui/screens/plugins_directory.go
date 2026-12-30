package screens

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pluginDirectory is the row that opens the plugin directory, and its plugins below it. The host asks GitHub for the list only when it is opened. installing is "listed " and the ID of the plugin that is being installed.
func pluginDirectory(cx *core.Scope, app *state.AppState, installing func() string, install func(protocol.PluginCatalogEntry)) core.Node {
	colors := ui.ColorsOf(cx)
	open, busy := core.NewSignal(cx, false), core.NewSignal(cx, false)
	entries := core.NewSignalFunc(cx, []protocol.PluginCatalogEntry(nil), nil)
	toggle := func() {
		if busy.GetUntracked() {
			return
		}
		if open.GetUntracked() {
			open.Set(false)
			return
		}
		busy.Set(true)
		app.LoadPluginCatalog(func(list protocol.PluginCatalog, err error) {
			busy.Set(false)
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			entries.Set(list.Entries)
			open.Set(true)
		})
	}
	return core.Group{
		settingItem(cx, app, "plugins.directory", motion.Button{
			TestID:    "plugin-directory",
			LabelFunc: func() string { return locales.PluginsFind(cx) },
			Expanded:  open.Get,
			OnPress:   func(core.PressEvent) { toggle() },
			Style:     core.Style{Direction: core.Column, AlignItems: core.AlignStretch, FocusVisible: ui.FocusRing(-2)},
			// The row is no button itself: that would add an arrow of its own to this one.
			Children: []core.Node{motion.FormRow{
				TitleFunc: func() string { return locales.PluginsFind(cx) },
				Control: core.Show{
					When: busy.Get,
					Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 16, LineWidth: 2, Tint: colors.Muted} },
					Else: func(cx *core.Scope) core.Node { return settingsArrow(cx, open.Get) },
				},
			}},
		}),
		motion.Reveal{When: open.Get, Then: func(cx *core.Scope) core.Node {
			return core.Each(entries.Get, func(e protocol.PluginCatalogEntry) string { return e.ID },
				func(cx *core.Scope, item func() protocol.PluginCatalogEntry, _ func() int) core.Node {
					id := item().ID
					installed := func() bool {
						return slices.ContainsFunc(app.Plugins.Get(), func(p protocol.PluginManifest) bool { return p.ID == id })
					}
					return motion.FormRow{
						TestID:     "plugin-found-" + id,
						TitleFunc:  func() string { return item().Name + " · " + item().Author },
						DetailFunc: func() string { return item().Description },
						Control: core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
							Children: []core.Node{
								motion.IconButton{
									TestID:    "plugin-found-code-" + id,
									Icon:      lucide.ExternalLink,
									Size:      26,
									LabelFunc: func() string { return strings.TrimPrefix(item().Website, "https://") },
									OnPress:   func() { cx.OpenURL(item().Website, nil) },
								},
								core.Show{
									When: installed,
									Then: func(cx *core.Scope) core.Node {
										return motion.State{TestID: "plugin-found-installed-" + id, TextFunc: func() string { return locales.PluginsInstalledSection(cx) }}
									},
									Else: func(cx *core.Scope) core.Node {
										return motion.Action{
											TestID:   "plugin-found-install-" + id,
											TextFunc: func() string { return locales.CliInstall(cx) },
											Variant:  ui.ButtonOutline,
											Size:     ui.SizeSmall,
											Busy:     func() bool { return installing() == "listed "+id },
											Disabled: func() bool { return installing() != "" },
											OnPress:  func() { install(item()) },
										}
									},
								},
							},
						},
					}
				})
		}},
	}
}
