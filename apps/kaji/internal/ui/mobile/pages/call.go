package pages

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneCall is the voice call: a page over the whole app, or a bar over whatever page shows once the user made it small.
func PhoneCall(cx *core.Scope, app *state.AppState) core.Node {
	call := app.Call
	return core.Show{When: func() bool { return call.SessionID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: call.Shrunk.Get, Then: func(cx *core.Scope) core.Node { return callBar(cx, app) }, Else: func(cx *core.Scope) core.Node {
			return core.Modal{
				Presentation: core.ModalFullScreen,
				// Going back leaves the call on. Only the red key ends it.
				OnRequestClose: func(string) { call.Shrunk.Set(true) },
				Children:       []core.Node{callPage(cx, app)},
			}
		}}
	}}
}

func callPage(cx *core.Scope, app *state.AppState) core.Node {
	call, colors := app.Call, phone.ColorsOf(cx)
	name := func() string { return workspace.CallName(app) }
	request := sessionRequest(cx, app, func() []state.ControlRequest {
		if ag := app.Session(call.SessionID.Get()); ag != nil {
			return sessionRequests(app, *ag)
		}
		return nil
	})
	asked := func() bool { return len(request()) > 0 }
	// A phone on its side has no room for the words under the face, so they stand beside it.
	low := core.NewMemo(cx, func() bool { return cx.Env().Window().Height < 500 }).Get
	avatar := core.NewMemo(cx, func() core.Points {
		if asked() || low() {
			return 72
		}
		return 148
	})
	who := func(cx *core.Scope) core.Node {
		return core.Group{phone.Label(name, phone.TypeTitle.Merge(core.Style{TextAlign: core.TextAlignCenter}), colors.Text, 2), workspace.CallStatus(cx, app, 16)}
	}
	face := func(cx *core.Scope) core.Node { return workspace.CallFace(cx, app, avatar.Get()) }
	// The room for the words is always there, so nothing moves while they come and go.
	words := func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pct(100), MinHeight: core.Pt(104), JustifyContent: core.JustifyCenter}, Children: []core.Node{workspace.CallCaption(cx, app, 18, 26, 4)}}
	}
	return core.View{TestID: "call-page", Role: core.RoleGroup, LabelFunc: func() string { return locales.CallPanel(cx, name()) },
		Style: phone.Fill.Merge(core.Style{PaddingEnv: core.EnvAll(core.EnvSafeArea)}), StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Padding: core.Symmetric(4, 8), FlexShrink: core.NoShrink}, Children: []core.Node{
				phone.IconButton{TestID: "call-shrink", Icon: lucide.ChevronDown, Size: 27, Tint: colors.Text, Label: func() string { return locales.CallShrink(cx) }, OnPress: func() { call.Shrunk.Set(true) }},
			}},
			core.Scroll{Style: phone.Fill, Children: []core.Node{
				core.View{Style: core.Style{MinHeight: core.Pct(100), Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.Symmetric(8, phone.Inset)}, Children: []core.Node{
					core.Show{When: low, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Width: core.Pct(100), Gap: 12}, Children: []core.Node{
							core.Dynamic(face), core.View{Style: phone.Grow.Merge(core.Style{AlignItems: core.AlignCenter}), Children: []core.Node{who(cx), words(cx)}},
						}}
					}, Else: func(cx *core.Scope) core.Node { return core.Group{who(cx), core.Dynamic(face), words(cx)} }},
					core.Show{When: asked, Then: func(cx *core.Scope) core.Node {
						return core.View{TestID: "call-request", Style: core.Style{Width: core.Pct(100)}, Children: []core.Node{sessionCardTo(app, "call-perm", request, func(id string) {
							call.Shrunk.Set(true)
							app.OpenSession(id)
						})}}
					}},
				}},
			}},
			core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.Edges{Top: 12, Bottom: 28}, FlexShrink: core.NoShrink}, Children: []core.Node{workspace.CallKeys(cx, app, 68, 32)}},
		}}
}

// callBar stands under the header of the page that shows, and opens the call again.
func callBar(cx *core.Scope, app *state.AppState) core.Node {
	call, colors := app.Call, phone.ColorsOf(cx)
	name, lasted := func() string { return workspace.CallName(app) }, workspace.CallLasted(cx, app)
	insets := core.Insets(cx)
	return core.View{TestID: "call-bar", PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), ZIndex: 40, AlignItems: core.AlignCenter}, StyleFunc: func() core.Style {
		return core.Style{Top: core.Pt(insets.Top + 62)}
	}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MaxWidth: core.Pct(90), Padding: core.Edges{Top: 4, Right: 6, Bottom: 4, Left: 8}, CornerRadius: 26, BorderWidth: 1, Shadows: []core.BoxShadow{ui.Shadow(0, 6, 20, 0, core.RGBA(0, .28))}}, StyleFunc: func() core.Style {
			return core.Style{Background: colors.BarFill(), BorderColor: colors.Line()}
		}, Children: []core.Node{
			base.Button{TestID: "call-return", LabelFunc: func() string { return locales.CallReturn(cx, name()) }, OnPress: func(core.PressEvent) { call.Shrunk.Set(false) },
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Right: 8}, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
					workspace.SessionFace(cx, app, call.Bot, 32),
					phone.Label(name, phone.TypeKind.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 1),
					phone.Label(lasted, phone.TypeMeta, colors.Muted, 1),
				}},
			workspace.CallHangUp(cx, app, "call-bar-hang-up", 40),
		}},
	}}
}

// botCallButton calls a bot, or goes back to the call with it.
func botCallButton(cx *core.Scope, app *state.AppState, bot func() protocol.Bot) core.Node {
	call := app.Call
	return core.Show{When: func() bool { return call.CanCallBot(bot()) }, Then: func(cx *core.Scope) core.Node {
		return phone.IconButton{TestID: "bot-call-btn", Icon: lucide.Phone, Label: func() string { return locales.CallStart(cx) }, Disabled: func() bool { return call.Opening.Get() != "" }, OnPress: func() { call.StartBot(core.Untracked(cx, bot).ID) }}
	}}
}
