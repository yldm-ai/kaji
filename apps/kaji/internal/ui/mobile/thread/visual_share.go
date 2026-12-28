package thread

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// visualShareSheet is VisualShareDialog on a phone.
func visualShareSheet(cx *core.Scope, f *reviewdata.ShareForm, shut func()) core.Node {
	colors := phone.ColorsOf(cx)
	shared := func() bool { return f.Shared.Get() != nil }
	padded := func(children ...core.Node) core.Node {
		return core.View{Style: core.Style{Gap: 16, Padding: core.Edges{Top: 8, Left: phone.Inset, Right: phone.Inset}}, Children: children}
	}
	named := func(label func() string, control core.Node) core.Node {
		return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{phone.Label(label, phone.TypeMeta, colors.Muted, 2), control}}
	}
	line := func(id string, text func() string, tint func() core.Color) core.Node {
		return core.View{TestID: id, Children: []core.Node{phone.Label(text, phone.TypeBody, tint, 0)}}
	}
	return phone.Sheet{TestID: "visual-share-dialog", Open: func() bool { return true }, OnClose: shut, Title: func() string {
		if shared() {
			return locales.VisualShareDone(cx)
		}
		return locales.VisualShare(cx)
	}, Children: []core.Node{
		padded(phone.Label(reviewdata.Saying(cx, locales.VisualSharePublic), phone.TypeBody, colors.Muted, 0)),
		core.Show{When: shared, Then: func(cx *core.Scope) core.Node {
			row := func(id string, text func() string, press func()) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					core.View{TestID: id, Style: phone.Grow, Children: []core.Node{phone.Label(text, phone.TypeBody, colors.Text, 0)}},
					phone.IconButton{TestID: id + "-copy", Icon: lucide.Copy, Label: reviewdata.Saying(cx, locales.ActionCopy), OnPress: press},
				}}
			}
			return padded(
				row("visual-share-address", f.SharedAddress, func() { reviewdata.CopySharedAddress(cx, f.App, core.Untracked(cx, f.SharedAddress)) }),
				core.Show{When: func() bool { return f.SharedPasscode() != "" }, Then: func(cx *core.Scope) core.Node {
					return named(reviewdata.Saying(cx, locales.SharedPagesPasscode), row("visual-share-shown-passcode", f.SharedPasscode, func() { cx.SetClipboard(core.Untracked(cx, f.SharedPasscode)) }))
				}},
				phone.Button{TestID: "visual-share-open", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.SharedPagesOpen), OnPress: func() { f.App.OpenWebLink(core.Untracked(cx, f.SharedAddress)) }},
			)
		}, Else: func(cx *core.Scope) core.Node {
			lock := &core.Ref{}
			return core.Group{
				core.Show{When: func() bool { return len(f.Choices()) > 1 }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "visual-share-update", Style: core.Style{Padding: core.Edges{Top: 8}}, Children: []core.Node{core.Each(f.Choices, func(id string) string { return id }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
						id := core.Untracked(cx, item)
						return phone.ActionRow{TestID: "visual-share-update-" + id, Text: func() string { return f.ChoiceLabel(id) }, Checked: func() bool { return f.Update.Get() == id }, OnPress: func() { f.PickPage(id) }}
					})}}
				}},
				padded(
					phone.OrderField{TestID: "visual-share-title", Label: reviewdata.Saying(cx, locales.VisualShareTitle), Value: f.Title.Get, OnChange: f.Title.Set},
					// The times change with the page that is replaced.
					named(reviewdata.Saying(cx, locales.VisualShareExpires), core.Dynamic(func(cx *core.Scope) core.Node {
						return phone.Segments(cx, "visual-share-days-", f.Times(), f.TimeLabel, strconv.Itoa, f.Days.Get, f.Days.Set)
					})),
					core.View{LabelFor: lock, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
						core.View{Style: phone.Grow, Children: []core.Node{phone.Label(f.PasscodeLabel, phone.TypeLabel, colors.Text, 2)}},
						phone.Switch{Ref: lock, TestID: "visual-share-lock", Label: f.PasscodeLabel, Checked: f.Locked.Get, OnChange: f.Locked.Set},
					}},
					core.Show{When: f.Locked.Get, Then: func(cx *core.Scope) core.Node {
						return phone.OrderField{TestID: "visual-share-passcode", Label: f.PasscodeLabel, Value: f.Passcode.Get, OnChange: f.Passcode.Set, Mono: true}
					}},
					core.Show{When: f.Short, Then: func(*core.Scope) core.Node { return line("visual-share-short", f.ShortHint, colors.Muted) }},
					core.Show{When: f.Pictures, Then: func(cx *core.Scope) core.Node {
						return line("visual-share-pictures", reviewdata.Saying(cx, locales.VisualShareWebPictures), colors.Muted)
					}},
					core.Each(f.Warnings, func(w string) string { return w }, func(_ *core.Scope, w func() string, _ func() int) core.Node {
						return line("visual-share-warning", w, colors.Danger)
					}),
					core.Show{When: func() bool { return f.Problem.Get() != "" }, Then: func(*core.Scope) core.Node {
						return line("visual-share-problem", f.Problem.Get, colors.Danger)
					}},
					phone.Button{TestID: "visual-share-press", Kind: phone.Primary, Text: f.PressLabel, Disabled: f.NotReady, Busy: f.Busy.Get, OnPress: f.Press},
				),
			}
		}},
	}}
}
