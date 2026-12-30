package thread

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// filePicks are the files chosen to share or attach together. They stay while the user goes through the folders.
type filePicks struct {
	on     *core.Signal[bool]
	chosen *core.Signal[[]protocol.FileEntry]
}

func newFilePicks(cx *core.Scope) filePicks {
	return filePicks{on: core.NewSignal(cx, false), chosen: core.NewSignalFunc(cx, []protocol.FileEntry(nil), nil)}
}

func (p filePicks) start(e ...protocol.FileEntry) { p.chosen.Set(e); p.on.Set(true) }
func (p filePicks) end()                          { p.on.Set(false); p.chosen.Set(nil) }

func (p filePicks) has(path string) bool {
	return slices.ContainsFunc(p.chosen.Get(), func(e protocol.FileEntry) bool { return e.Path == path })
}

func (p filePicks) toggle(e protocol.FileEntry) {
	p.chosen.Update(func(prev []protocol.FileEntry) []protocol.FileEntry {
		same := func(o protocol.FileEntry) bool { return o.Path == e.Path }
		if slices.ContainsFunc(prev, same) {
			return slices.DeleteFunc(slices.Clone(prev), same)
		}
		return append(slices.Clone(prev), e)
	})
}

// mark is the circle before a file while files are being chosen, in the place of its icon.
func (p filePicks) mark(cx *core.Scope, path string) core.Node {
	colors := phone.ColorsOf(cx)
	picked := func() bool { return p.has(path) }
	return core.View{Style: core.Style{Width: core.Pt(21), Height: core.Pt(21), CornerRadius: 10.5, BorderWidth: 1.5, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		if picked() {
			return core.Style{Background: colors.AccentFill(), BorderColor: colors.AccentFill()}
		}
		return core.Style{BorderColor: colors.Border()}
	}, Children: []core.Node{core.Show{When: picked, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 14, colors.OnAccent) }}}}
}

// pickBar says how many files are chosen and what can be done with them, under the list.
func (f *phoneFiles) pickBar(cx *core.Scope) core.Node {
	app, p, colors := f.app, f.picks, f.colors
	off := func() bool { return !phone.Online(app) || len(p.chosen.Get()) == 0 }
	button := func(id string, icon phone.Icon, label func(*core.Scope) string, disabled func() bool, press func([]protocol.FileEntry)) core.Node {
		return phone.IconButton{TestID: id, Icon: icon, Label: reviewdata.Saying(cx, label), Disabled: disabled, OnPress: func() {
			chosen := p.chosen.GetUntracked()
			p.end()
			press(chosen)
		}}
	}
	return core.View{TestID: "explorer-pick-bar", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(52), Padding: core.Edges{Left: phone.Inset, Right: 4}, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}, Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
	}, Children: []core.Node{
		phone.Label(func() string { return locales.ShellSelectedCount(cx, len(p.chosen.Get())) }, phone.TypeButton.Merge(phone.Grow), colors.Text, 1),
		button("explorer-pick-attach", lucide.Paperclip, locales.ExplorerAttachChat, off, func(all []protocol.FileEntry) { app.AttachWorkspaceFiles(all...) }),
		button("explorer-pick-share", lucide.Share, func(cx *core.Scope) string { return locales.ExplorerShareSelected(cx, len(p.chosen.Get())) }, off, app.ShareFiles),
		button("explorer-pick-end", lucide.X, locales.ActionCancel, nil, func([]protocol.FileEntry) {}),
	}}
}
