package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// studioAppDialog gets Kaji Studio when the Studio button finds none on this computer.
func studioAppDialog(cx *core.Scope, app *state.AppState) core.Node {
	st := app.StudioApp
	colors := ui.ColorsOf(cx)
	phase := func(want ...state.StudioAppPhase) func() bool {
		return func() bool {
			for _, p := range want {
				if st.Phase.Get() == p {
					return true
				}
			}
			return false
		}
	}
	message := func() string {
		switch st.Phase.Get() {
		case state.StudioAppDownloading:
			if st.Total.Get() == 0 {
				return ""
			}
			return locales.StudioAppProgress(cx, protocol.FormatBytes(uint64(st.Loaded.Get())), protocol.FormatBytes(uint64(st.Total.Get())))
		case state.StudioAppInstalling:
			return locales.StudioAppDrag(cx)
		case state.StudioAppNone:
			return locales.StudioAppNone(cx)
		case state.StudioAppFailed:
			return locales.StudioAppFailed(cx, st.Err.Get())
		}
		return locales.StudioAppOffer(cx)
	}
	tone := func() core.Color {
		if st.Phase.Get() == state.StudioAppFailed {
			return colors.Danger()
		}
		return colors.Text()
	}
	return motion.Dialog{
		TestID:    "studio-app-dialog",
		Open:      st.Open.Get,
		TitleFunc: func() string { return "Kaji Studio" },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(420), core.Pt(440)),
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				st.Close()
			}
		},
		Children: []core.Node{core.View{Style: core.Style{Gap: 14, Width: core.Pct(100)}, Children: []core.Node{
			core.Show{When: phase(state.StudioAppDownloading), Then: func(*core.Scope) core.Node {
				return ui.Progress{
					TestID:        "studio-app-progress",
					Value:         func() float32 { return 100 * float32(st.Loaded.Get()) / float32(max(1, st.Total.Get())) },
					Indeterminate: func() bool { return st.Total.Get() == 0 },
					LabelFunc:     func() string { return locales.StudioAppDownload(cx) },
				}
			}},
			theme.Textf(message, 13, ui.Regular, tone),
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8}, Children: []core.Node{
				motion.Action{TestID: "studio-app-close", TextFunc: func() string {
					if st.Phase.Get() == state.StudioAppDownloading {
						return locales.ActionCancel(cx)
					}
					return locales.ActionClose(cx)
				}, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: st.Close},
				core.Show{When: phase(state.StudioAppFailed, state.StudioAppNone), Then: func(*core.Scope) core.Node {
					return motion.Action{TestID: "studio-app-page", TextFunc: func() string { return locales.StudioAppPage(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: st.OpenPage}
				}},
				core.Show{When: phase(state.StudioAppOffered, state.StudioAppFailed), Then: func(*core.Scope) core.Node {
					return motion.Action{TestID: "studio-app-get", TextFunc: func() string { return locales.StudioAppDownload(cx) }, Size: ui.SizeSmall, OnPress: st.Get}
				}},
				core.Show{When: phase(state.StudioAppInstalling), Then: func(*core.Scope) core.Node {
					return motion.Action{TestID: "studio-app-open", TextFunc: func() string { return locales.StudioAppOpen(cx) }, Size: ui.SizeSmall, OnPress: st.Launch}
				}},
			}},
		}}},
	}
}
