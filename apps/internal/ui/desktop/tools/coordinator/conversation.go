package coordinator

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

func (d *desk) header(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	title := func() string {
		if a := d.SelectedSession(); a != nil {
			return cmp.Or(a.Title, locales.CoordinatorMain(cx))
		}
		return locales.CoordinatorNewMain(cx)
	}
	return core.View{Style: core.Style{Height: core.Pt(56), Padding: core.Symmetric(0, 18), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.NoShrink}, Children: []core.Node{
		line(title, colors.Text),
		core.Show{When: d.side, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				workspace.SideChatChanges(cx, d.AppState),
				motion.Action{TestID: "coord-return", TextFunc: func() string { return locales.CoordinatorReturn(cx) }, Icon: lucide.MessageSquareShare, Variant: ui.ButtonOutline, Size: ui.SizeSmall,
					Disabled: func() bool {
						id := d.SelectedSessionID.Get()
						return id == "" || state.SideChatAnswer(d.TimelineSignal(id).Get()) == ""
					}, OnPress: func() { d.AddSideChatToChat(d.SelectedSessionID.GetUntracked()) }},
				motion.IconButton{TestID: "coord-rename", Icon: lucide.Pencil, Size: 28, LabelFunc: func() string { return locales.ActionRename(cx) }, OnPress: func() { d.renaming.Set(true) }},
				motion.IconButton{TestID: "coord-archive", Icon: lucide.Archive, Size: 28, LabelFunc: func() string { return locales.CoordinatorArchive(cx) }, OnPress: func() {
					if a := d.SelectedSession(); a != nil && a.SideChatOf != "" {
						d.show(a.SideChatOf)
						d.ArchiveSession(a.ID)
					}
				}},
			}
		}},
	}}
}

func (d *desk) empty(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Padding: core.Symmetric(56, 20), Gap: 14, AlignItems: core.AlignCenter}, Children: []core.Node{
		theme.Icon(lucide.MessagesSquare, 30, colors.Accent),
		theme.Textf(func() string { return locales.CoordinatorEmpty(cx) }, 22, ui.Medium, colors.Text),
	}}
}

func (d *desk) welcome(cx *core.Scope) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 16}, Children: []core.Node{
		theme.Textf(func() string { return locales.CoordinatorStart(cx) }, 24, ui.Medium, ui.ColorsOf(cx).Text),
		motion.Action{TestID: "coord-welcome", TextFunc: func() string { return locales.CoordinatorChooseWorkspace(cx) }, Icon: lucide.FolderOpen, OnPress: func() { d.choosing.Set(true) }},
		motion.Action{TestID: "welcome-start-demo", TextFunc: func() string { return locales.WelcomeStartDemo(cx) }, Variant: ui.ButtonGhost, OnPress: d.CreateDemoWorkspace},
	}}
}
