package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// CanShare reports whether the visual can become a public page (tracked).
func (v visual) CanShare() bool { return v.ready() && v.app.SharedPages.CanShare() }

// ShareForm asks what would go out if the visual were shared.
func (v visual) ShareForm(cx *core.Scope) *reviewdata.ShareForm {
	return reviewdata.NewShareForm(cx, v.app, v.session, v.item.VisualID, v.Page.GetUntracked)
}

// VisualShareDialog makes a visual public: what goes out, where and for how long, and after the press the address.
func VisualShareDialog(cx *core.Scope, f *reviewdata.ShareForm, shut func()) core.Node {
	colors := ui.ColorsOf(cx)
	shared := func() bool { return f.Shared.Get() != nil }
	named := func(label func() string, control core.Node) core.Node {
		return core.View{Style: core.Style{Gap: 5}, Children: []core.Node{theme.Textf(label, 12, ui.Medium, colors.Muted), control}}
	}
	line := func(id string, text func() string, tint func() core.Color) core.Node {
		t := theme.Textf(text, 12.5, ui.Regular, tint)
		t.TestID = id
		return t
	}
	return motion.Dialog{
		TestID: "visual-share-dialog", Open: func() bool { return true },
		TitleFunc: func() string {
			if shared() {
				return locales.VisualShareDone(cx)
			}
			return locales.VisualShare(cx)
		},
		DescriptionFunc: func() string { return locales.VisualSharePublic(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				shut()
			}
		},
		StyleFunc: func() core.Style { return core.Style{Width: core.Pt(460)} },
		Children: []core.Node{core.Show{When: shared, Then: func(cx *core.Scope) core.Node {
			row := func(id string, text func() string, press func()) core.Node {
				value := theme.Textf(text, 12.5, ui.Regular, colors.Text)
				value.TestID, value.Selectable = id, core.SelectableOn
				value.Style.FontFamily, value.Style.FlexGrow, value.Style.FlexShrink = ui.Mono, 1, core.Shrink(1)
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{value,
					motion.IconButton{TestID: id + "-copy", Icon: lucide.Copy, Size: 26, LabelFunc: func() string { return locales.ActionCopy(cx) }, OnPress: press}}}
			}
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				row("visual-share-address", f.SharedAddress, func() { reviewdata.CopySharedAddress(cx, f.App, core.Untracked(cx, f.SharedAddress)) }),
				core.Show{When: func() bool { return f.SharedPasscode() != "" }, Then: func(cx *core.Scope) core.Node {
					return named(func() string { return locales.SharedPagesPasscode(cx) }, row("visual-share-shown-passcode", f.SharedPasscode, func() { cx.SetClipboard(core.Untracked(cx, f.SharedPasscode)) }))
				}},
			}}
		}, Else: func(cx *core.Scope) core.Node {
			lock := &core.Ref{}
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				core.Show{When: func() bool { return len(f.Choices()) > 1 }, Then: func(cx *core.Scope) core.Node {
					label := func() string { return locales.SharedPagesAddress(cx) }
					return named(label, motion.Select[string]{TestID: "visual-share-update", Value: f.Update.Get, LabelFunc: label, OnChange: f.PickPage, OptionsFunc: func() []ui.Option[string] {
						var out []ui.Option[string]
						for _, id := range f.Choices() {
							out = append(out, ui.Option[string]{Value: id, Label: f.ChoiceLabel(id)})
						}
						return out
					}})
				}},
				named(func() string { return locales.VisualShareTitle(cx) }, motion.Input{TestID: "visual-share-title", Value: f.Title.Get, OnChange: f.Title.Set, LabelFunc: func() string { return locales.VisualShareTitle(cx) }}),
				named(func() string { return locales.VisualShareExpires(cx) }, motion.Select[int]{TestID: "visual-share-days", Value: f.Days.Get, LabelFunc: func() string { return locales.VisualShareExpires(cx) }, OnChange: f.Days.Set, OptionsFunc: func() []ui.Option[int] {
					var out []ui.Option[int]
					for _, days := range f.Times() {
						out = append(out, ui.Option[int]{Value: days, Label: f.TimeLabel(days)})
					}
					return out
				}}),
				core.View{LabelFor: lock, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
					theme.Textf(f.PasscodeLabel, 13, ui.Regular, colors.Text),
					motion.Switch{Ref: lock, TestID: "visual-share-lock", Checked: f.Locked.Get, OnChange: f.Locked.Set, LabelFunc: f.PasscodeLabel},
				}},
				core.Show{When: f.Locked.Get, Then: func(cx *core.Scope) core.Node {
					return motion.Input{TestID: "visual-share-passcode", Value: f.Passcode.Get, OnChange: f.Passcode.Set, LabelFunc: f.PasscodeLabel, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, Style: core.Style{FontFamily: ui.Mono}}
				}},
				core.Show{When: f.Short, Then: func(*core.Scope) core.Node { return line("visual-share-short", f.ShortHint, colors.Muted) }},
				core.Show{When: f.Pictures, Then: func(cx *core.Scope) core.Node {
					return line("visual-share-pictures", func() string { return locales.VisualShareWebPictures(cx) }, colors.Muted)
				}},
				core.Each(f.Warnings, func(w string) string { return w }, func(_ *core.Scope, w func() string, _ func() int) core.Node {
					return line("visual-share-warning", w, colors.Danger)
				}),
				core.Show{When: func() bool { return f.Problem.Get() != "" }, Then: func(*core.Scope) core.Node {
					return line("visual-share-problem", f.Problem.Get, colors.Danger)
				}},
			}}
		}}},
		Footer: []core.Node{
			motion.Action{TestID: "visual-share-close", Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: shut, TextFunc: func() string {
				if shared() {
					return locales.ActionClose(cx)
				}
				return locales.ActionCancel(cx)
			}},
			core.Show{When: shared, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "visual-share-open", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, TextFunc: func() string { return locales.SharedPagesOpen(cx) }, OnPress: func() { f.App.OpenWebLink(core.Untracked(cx, f.SharedAddress)) }}
			}, Else: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "visual-share-press", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, TextFunc: f.PressLabel, Disabled: f.NotReady, OnPress: f.Press}
			}},
		},
	}
}
