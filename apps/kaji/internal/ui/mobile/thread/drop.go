package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// dropTarget lets page take files and pictures dragged from another app, as an iPad with two apps side by side does. They go into the next message.
func (t *phoneThread) dropTarget(cx *core.Scope, page core.View) core.Node {
	over := core.NewSignal(cx, false)
	page.OnFileDragEnter = func() { over.Set(true) }
	page.OnFileDragLeave = func() { over.Set(false) }
	page.OnFileDrop = func(uris []string) {
		over.Set(false)
		t.App.AttachDropped(uris)
	}
	page.Children = append(page.Children, core.Show{When: over.Get, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "thread-drop", PointerEvents: core.PointerEventsNone, Style: core.Style{Position: core.Absolute, Top: core.Pt(8), Right: core.Pt(8), Bottom: core.Pt(8), Left: core.Pt(8), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10, BorderWidth: 2}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: func() core.Style {
			return phone.SheetStyle(cx, t.colors).Merge(core.Style{BorderColor: t.colors.AccentFill()})
		}, Children: []core.Node{
			theme.Icon(lucide.Paperclip, 28, t.colors.Text),
			phone.Label(func() string { return locales.ChatDropFilesTitle(cx) }, phone.TypeButton, t.colors.Text, 0),
		}}
	}})
	return page
}
