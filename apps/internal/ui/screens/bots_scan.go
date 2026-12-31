package screens

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	qrcode "github.com/skip2/go-qrcode"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scanSide is the width of the QR code. Its link is long, so the code has many small squares.
const scanSide core.Points = 208

// larkConsole is where one makes an app of Lark and finds its secret.
const larkConsole = "https://open.larksuite.com/app"

// ChatScan offers to have Feishu make the app of a bot after the user scanned a QR code, so that nobody has to copy its secret. Lark makes the app too but never hands out its secret (https://github.com/larksuite/cli/issues/2873), so there it leads to the developer console, and for the app ID of login to the page that switches on what the bot needs. target is the chat of the connector, and added runs once the bot has it.
func ChatScan(app *state.AppState, kind, target *core.Signal[string], login ChatLogin, added func(), button func(id string, text func() string, press func()) core.Node) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		// Another bot or service ends the scan with this scope.
		k, bot := protocol.BotConnectorKind(kind.Get()), app.Bots.SelectedBotID.Get()
		colors := ui.ColorsOf(cx)
		if k == protocol.BotConnectorLark {
			return core.Group{
				button("bot-lark-console", func() string { return locales.BotsLarkConsole(cx) }, func() { cx.OpenURL(larkConsole, nil) }),
				core.Show{When: func() bool { return strings.TrimSpace(login.app.Get()) != "" }, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						button("bot-lark-switch-on", func() string { return locales.BotsLarkSwitchOn(cx) }, func() {
							cx.OpenURL(protocol.BotAppPage(k, strings.TrimSpace(login.app.GetUntracked())), nil)
						}),
						theme.Textf(func() string { return locales.BotsLarkApproval(cx) }, 12.5, ui.Regular, colors.Muted),
					}
				}},
			}
		}
		if k != protocol.BotConnectorFeishu || bot == "" {
			return nil
		}
		open, page, minutes := core.NewSignal(cx, false), core.NewSignal(cx, ""), core.NewSignal(cx, 10)
		stop := func() {}
		cx.Cleanup(func() { stop() })
		picture := core.NewMemoFunc(cx, func() []byte {
			if page.Get() == "" {
				return nil
			}
			png, err := qrcode.Encode(page.Get(), qrcode.Low, 3*int(scanSide))
			if err != nil {
				return nil
			}
			return png
		}, nil)
		hint := func(cx *core.Scope) string { return locales.BotsScanHint(cx, strconv.Itoa(minutes.Get())) }
		start := func() {
			page.Set("")
			open.Set(true)
			stop = app.Bots.ScanConnector(protocol.BotConnector{BotID: bot, Kind: k, Enabled: true, ChannelOrRepo: target.GetUntracked()}, func(link string, m int) {
				page.Set(link)
				minutes.Set(m)
			}, func(ok bool) {
				open.Set(false)
				if ok {
					added()
				}
			})
		}
		return core.Show{
			When: open.Get,
			Then: func(cx *core.Scope) core.Node {
				ref := &core.Ref{}
				// The button is often at the bottom edge, and the code is of no use when only half of it shows.
				cx.Post(func() { ref.Reveal(core.RevealOptions{}) })
				return core.View{Ref: ref, TestID: "bot-scan", Style: core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(8, 0)}, Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(12), CornerRadius: 12, Background: core.RGB(0xffffff)},
						Children: []core.Node{core.View{Style: core.Style{Width: core.Pt(scanSide), Height: core.Pt(scanSide), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{core.Show{
							When: func() bool { return len(picture.Get()) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return core.Image{TestID: "bot-scan-code", LabelFunc: func() string { return hint(cx) }, SourceFunc: func() core.ImageSource { return core.ImageSource{Data: picture.Get()} }, Style: core.Style{Width: core.Pt(scanSide), Height: core.Pt(scanSide)}}
							},
							Else: func(cx *core.Scope) core.Node {
								return ui.Spinner{Size: 20, Tint: func() core.Color { return core.RGB(0x808080) }}
							},
						}}}},
					},
					theme.Textf(func() string { return hint(cx) }, 12.5, ui.Regular, colors.Muted),
					core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
						core.Show{When: func() bool { return page.Get() != "" }, Then: func(cx *core.Scope) core.Node {
							return button("bot-scan-open", func() string { return locales.BotsScanOpen(cx) }, func() { cx.OpenURL(page.GetUntracked(), nil) })
						}},
						button("bot-scan-cancel", func() string { return locales.ActionCancel(cx) }, func() {
							stop()
							open.Set(false)
						}),
					}},
					theme.Textf(func() string { return locales.BotsScanLark(cx) }, 12.5, ui.Regular, colors.Muted),
					button("bot-scan-by-hand", func() string { return locales.BotsScanByHand(cx) }, func() { kind.Set(string(protocol.BotConnectorLark)) }),
				}}
			},
			Else: func(cx *core.Scope) core.Node {
				return button("bot-scan-btn", func() string { return locales.BotsScan(cx) }, start)
			},
		}
	})
}
