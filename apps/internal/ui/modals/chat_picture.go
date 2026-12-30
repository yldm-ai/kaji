package modals

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/content/chatpicture"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// chatPictureDialog shows some messages of a conversation as the picture they become, beside the list to choose them from.
func chatPictureDialog(cx *core.Scope, app *state.AppState) core.Node {
	p := app.ChatPicture
	open := func() bool { return len(p.Messages.Get()) > 0 }
	return motion.Dialog{
		TestID:    "chat-picture",
		Open:      open,
		TitleFunc: func() string { return locales.ChatPicture(cx) },
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(min(cx.Env().Window().Width-40, 920))}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				p.Close()
			}
		},
		Children: []core.Node{core.Show{When: open, Then: func(cx *core.Scope) core.Node { return chatPictureBody(cx, app) }}},
	}
}

func chatPictureBody(cx *core.Scope, app *state.AppState) core.Node {
	p := app.ChatPicture
	colors := ui.ColorsOf(cx)
	page := new(core.Ref)
	busy := core.NewSignal(cx, false)
	// The page that is loaded: a picture taken before that would be of the one before.
	loaded := core.NewSignal(cx, false)
	source := core.NewMemo(cx, func() core.WebSource { return core.WebHTML(chatPicturePage(cx, p), "") }).Get
	cx.Effect(func() {
		source()
		loaded.Set(false)
	})
	take := func(then func(png []byte)) func() {
		return func() {
			busy.Set(true)
			page.Snapshot(core.WebSnapshot{FullPage: true}, func(png []byte, err error) {
				busy.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				then(chatpicture.Trim(png))
			})
		}
	}
	action := func(id string, icon func() *core.SVG, text func(*core.Scope) string, variant ui.ButtonVariant, press func()) core.Node {
		return motion.Action{
			TestID: id, Icon: icon, TextFunc: func() string { return text(cx) }, Variant: variant, Size: ui.SizeSmall, OnPress: press,
			Disabled: func() bool { return busy.Get() || !loaded.Get() || len(p.Chosen()) == 0 },
		}
	}
	height := func() core.Points { return max(min(cx.Env().Window().Height-220, 560), 160) }
	return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
		core.View{
			Style:     core.Style{Direction: core.Row, Gap: 12},
			StyleFunc: func() core.Style { return core.Style{Height: core.Pt(height())} },
			Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(250), FlexShrink: core.NoShrink, Gap: 6}, Children: []core.Node{
					chatPictureRow(cx, "chat-picture-all", nil, func() string { return locales.ChatPictureAll(cx) }, nil, p.HasAll, p.ChooseAll),
					core.List{
						TestID: "chat-picture-messages",
						Style:  core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
						Count:  func() int { return len(p.Messages.Get()) },
						RowType: func(i int) any {
							messages := p.Messages.Get()
							return i >= 0 && i < len(messages) && messages[i].User
						},
						Row: func(cx *core.Scope, row core.ListRow) core.Node {
							isUser, _ := row.Type().(bool)
							icon := lucide.Bot
							if isUser {
								icon = lucide.User
							}
							msg := core.NewMemo(cx, func() state.ChatPictureMessage {
								messages, i := p.Messages.Get(), row.Index()
								if i >= 0 && i < len(messages) {
									return messages[i]
								}
								return state.ChatPictureMessage{}
							}).Get
							line := core.NewMemo(cx, func() string { return chatPictureLine(msg().Text) }).Get
							return chatPictureRow(cx, "", func() string { return "chat-picture-" + strconv.Itoa(row.Index()) }, line, icon,
								func() bool { return p.Has(msg().Row) },
								func(on bool) { p.Choose(core.Untracked(cx, msg).Row, on) })
						},
					},
				}},
				core.View{
					Style:     core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), CornerRadius: 8, BorderWidth: 1, Overflow: core.Hidden},
					StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line(), Background: colors.Background()} },
					Children: []core.Node{core.WebView{
						TestID: "chat-picture-page", Ref: page, SourceFunc: source,
						Incognito: true, NoJavaScript: true, Subresources: &core.WebSubresources{}, AllowNavigation: []string{},
						LabelFunc: func() string { return locales.ChatPicture(cx) },
						OnLoad:    func(core.WebNavigation) { loaded.Set(true) },
						OnError:   func(err error) { app.NotifyError(err.Error()) },
						Style:     core.Style{FlexGrow: 1},
					}},
				},
			},
		},
		core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8}, Children: []core.Node{
			action("chat-picture-copy", lucide.Copy, locales.ActionCopy, ui.ButtonOutline, take(p.Copy)),
			action("chat-picture-save", lucide.Download, locales.ActionSave, ui.ButtonPrimary, take(p.Save)),
		}},
	}}
}

func chatPictureRow(cx *core.Scope, id string, idFunc func() string, text func() string, icon func() *core.SVG, on func() bool, set func(bool)) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{motion.Checkbox{TestID: id, TestIDFunc: idFunc, Checked: on, OnChange: set, LabelFunc: text}}
	if icon != nil {
		children = append(children, theme.Icon(icon, 13, colors.Muted))
	}
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 4)},
		Children: append(children, core.Text{
			ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text),
		}),
	}
}

// chatPictureLine is the beginning of a message on one line.
func chatPictureLine(text string) string {
	r := []rune(text)
	return strings.Join(strings.Fields(string(r[:min(len(r), 200)])), " ")
}

// chatPicturePage is the page of the chosen messages in the colors of the app.
func chatPicturePage(cx *core.Scope, p *state.ChatPictureState) string {
	colors := ui.ColorsOf(cx)
	hex := func(c core.Color) string { return fmt.Sprintf("#%08x", uint32(c)) }
	var messages []chatpicture.Message
	for _, m := range p.Chosen() {
		messages = append(messages, chatpicture.Message{User: m.User, Text: m.Text})
	}
	sent := theme.MessageLookOf(cx, ui.Mix(colors.Background(), colors.Accent(), 0.10))
	return chatpicture.Page(messages, chatpicture.Theme{
		Background: hex(colors.Background()), Text: hex(colors.Text()), Muted: hex(colors.Muted()),
		Bubble: hex(sent.Fill), BubbleText: hex(sent.Text), Code: hex(colors.Inset()), Line: hex(colors.Line()),
	})
}
