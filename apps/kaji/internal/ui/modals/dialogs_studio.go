package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// studioAppDialog says where to get Kaji Studio when the Studio button finds none on this computer.
func studioAppDialog(cx *core.Scope, app *state.AppState) core.Node {
	open := app.StudioApp.Missing
	if !app.StudioApp.Released() {
		return motion.AlertDialog{
			TestID:          "studio-app-dialog",
			Open:            open.Get,
			TitleFunc:       func() string { return "Kaji Studio" },
			DescriptionFunc: func() string { return locales.StudioAppNotOnLinux(cx) },
			OnOpenChange:    func(o bool, _ base.Reason) { open.Set(o) },
			Actions: []ui.AlertAction{{
				TestID:   "studio-app-close",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Role:     core.AlertCancel,
				OnPress:  func() { open.Set(false) },
			}},
		}
	}
	return motion.AlertDialog{
		TestID:          "studio-app-dialog",
		Open:            open.Get,
		TitleFunc:       func() string { return "Kaji Studio" },
		DescriptionFunc: func() string { return locales.StudioAppOffer(cx) },
		OnOpenChange:    func(o bool, _ base.Reason) { open.Set(o) },
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { open.Set(false) },
			},
			{
				TestID:   "studio-app-page",
				TextFunc: func() string { return locales.StudioAppPage(cx) },
				OnPress:  app.StudioApp.OpenPage,
			},
		},
	}
}
