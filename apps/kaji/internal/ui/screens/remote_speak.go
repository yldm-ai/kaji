package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteTalking reports whether the user speaks to the other computer (tracked).
func remoteTalking(app *state.AppState) func() bool {
	return func() bool { return app.Talk.Phase.Get() != "" }
}

// remoteMicrophone listens after a tap, and another types what was said on the other computer. It ends with the key bar.
func remoteMicrophone(cx *core.Scope, app *state.AppState) core.Node {
	talking := remoteTalking(app)
	cx.Cleanup(app.Talk.Cancel)
	return core.View{Style: core.Style{Width: core.Pt(48), FlexShrink: core.NoShrink}, Children: []core.Node{remoteKeyCap{id: "remote-desktop-speak", icon: lucide.Mic, labelFunc: func() string {
		if talking() {
			return locales.RemoteDesktopSpeakEnd(cx)
		}
		return locales.RemoteDesktopSpeak(cx)
	}, width: 48, on: talking, press: func() {
		if app.Talk.Phase.GetUntracked() != "" {
			app.Talk.Release(cx, false)
			return
		}
		if app.Talk.Begin(cx, func(words string, _ bool) {
			app.RemoteDesktop.Send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: words})
		}) {
			cx.PlayHaptic(core.HapticMedium)
		}
	}}.node(cx)}}
}

// remoteHeard shows what was heard so far, with a way to drop it.
func remoteHeard(cx *core.Scope, app *state.AppState) core.Node {
	words := func() string {
		switch said := app.Talk.Words.Get(); {
		case said != "":
			return said
		case app.Talk.Phase.Get() == state.TalkEnding:
			return locales.VoiceStateTranscribing(cx)
		}
		return locales.VoiceStateListening(cx)
	}
	return core.View{TestID: "remote-desktop-heard", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Left: 6}}, Children: []core.Node{
		// The newest words stay in view.
		core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MaxHeight: core.Pt(60), Overflow: core.Hidden, JustifyContent: core.JustifyEnd}, Children: []core.Node{
			theme.Textf(words, 15, ui.Regular, func() core.Color {
				if app.Talk.Words.Get() == "" {
					return remoteTheme(cx).Dim
				}
				return remoteTheme(cx).Text
			}),
		}},
		remoteKeyCap{id: "remote-desktop-speak-cancel", icon: lucide.X, labelFunc: func() string { return locales.ActionCancel(cx) }, width: 48, press: app.Talk.Cancel}.node(cx),
	}}
}
