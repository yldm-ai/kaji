package workspace

import (
	"cmp"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The parts of a voice call, which the desktop's panel and the phone's page put together.

const (
	// callStage is the room around the avatar in sizes of it, which its rings fill at their largest.
	callStage = 1.7
	// callEnd is the red of the key that hangs up, dark enough for its white mark in both themes.
	callEnd = 0xD13438
)

func callSession(app *state.AppState) protocol.SessionSnapshot {
	if a := app.Session(app.Call.SessionID.Get()); a != nil {
		return *a
	}
	return protocol.SessionSnapshot{}
}

// CallName is who is on the line (tracked). A bot is called by its name, any other session goes by its title.
func CallName(app *state.AppState) string {
	a := callSession(app)
	return cmp.Or(app.Call.Bot().Name, a.Title, a.Provider)
}

// CallLasted is how long the call has lasted, "" until it is connected.
func CallLasted(cx *core.Scope, app *state.AppState) func() string {
	now := EverySecond(cx)
	return func() string {
		if app.Call.Phase() == state.CallConnecting {
			return ""
		}
		return FormatElapsed(max(now().Sub(app.Call.StartedAt.Get()), 0).Truncate(time.Second))
	}
}

// CallStatus is the line under the name: what the call is doing and how long it has lasted.
func CallStatus(cx *core.Scope, app *state.AppState, size core.Points) core.Node {
	colors, call := ui.ColorsOf(cx), app.Call
	status := func() string {
		switch a := callSession(app); {
		case len(a.PendingPermissions) > 0:
			return theme.AttentionLabel(cx, state.AttentionPermission)
		case len(a.PendingQuestions) > 0:
			return theme.AttentionLabel(cx, state.AttentionQuestion)
		}
		switch call.Phase() {
		case state.CallConnecting:
			return locales.CallConnecting(cx)
		case state.CallTranscribing:
			return locales.VoiceStateTranscribing(cx)
		case state.CallPreparing:
			return locales.CallPreparing(cx)
		case state.CallThinking:
			return locales.VoiceStateThinking(cx)
		case state.CallSpeaking:
			return locales.VoiceStateSpeaking(cx)
		case state.CallListening:
			if call.MicOff.Get() {
				return locales.VoiceStateMuted(cx)
			}
		}
		return locales.VoiceStateListening(cx)
	}
	return core.View{Style: core.Style{Direction: core.Row, Gap: 6, MinHeight: core.Pt(18), AlignItems: core.AlignCenter}, Children: []core.Node{
		core.Text{TestID: "call-status", ContentFunc: status, MaxLines: 1, Style: core.Style{FontSize: size}, StyleFunc: theme.Colored(colors.Muted)},
		core.Text{TestID: "call-time", ContentFunc: CallLasted(cx, app), MaxLines: 1, Style: core.Style{FontSize: size, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(colors.Faint)},
	}}
}

// CallFace is who is on the line in rings that swell with the voice. While the agent speaks, pressing it silences what is being said.
func CallFace(cx *core.Scope, app *state.AppState, avatar core.Points) core.Node {
	call := app.Call
	stage := avatar * callStage
	return motion.Button{
		TestID:    "call-interrupt",
		LabelFunc: func() string { return locales.CallInterrupt(cx) },
		Disabled:  func() bool { p := call.Phase(); return p != state.CallPreparing && p != state.CallSpeaking },
		OnPress:   func(core.PressEvent) { call.Interrupt() },
		Style:     core.Style{Width: core.Pt(stage), Height: core.Pt(stage), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: stage / 2, FlexShrink: core.NoShrink},
		Children: []core.Node{
			callRing(cx, call, avatar, 1.62, .10),
			callRing(cx, call, avatar, 1.34, .18),
			SessionFace(cx, app, call.Bot, avatar),
		},
	}
}

// CallCaption is what is being said, or what went wrong with the last words.
func CallCaption(cx *core.Scope, app *state.AppState, size, line core.Points, lines int) core.Node {
	colors, call := ui.ColorsOf(cx), app.Call
	return core.Text{TestID: "call-caption", MaxLines: lines, ContentFunc: func() string { return cmp.Or(call.Problem.Get(), call.Caption.Get()) }, Style: core.Style{FontSize: size, LineHeight: line, TextAlign: core.TextAlignCenter}, StyleFunc: func() core.Style {
		if call.Problem.Get() != "" {
			return core.Style{Color: theme.StatusDanger(cx.Dark())}
		}
		return core.Style{Color: colors.Text()}
	}}
}

// CallKeys are the speaker, the microphone and hanging up, size wide each.
func CallKeys(cx *core.Scope, app *state.AppState, size, gap core.Points) core.Node {
	call := app.Call
	return core.View{Style: core.Style{Direction: core.Row, Gap: gap}, Children: []core.Node{
		callToggle(cx, "call-speaker", size, call.SpeakerOff.Get, lucide.Volume2, lucide.VolumeX, locales.CallSpeakerOff, locales.CallSpeakerOn, call.ToggleSpeaker),
		CallMic(cx, app, "call-mic", size),
		CallHangUp(cx, app, "call-hang-up", size),
	}}
}

// CallMic controls the same microphone from the full call and the phone bar.
func CallMic(cx *core.Scope, app *state.AppState, testID string, size core.Points) core.Node {
	call := app.Call
	return callToggle(cx, testID, size, call.MicOff.Get, lucide.Mic, lucide.MicOff, locales.CallMicOff, locales.CallMicOn, call.ToggleMic)
}

// CallHangUp is the red key that ends the call.
func CallHangUp(cx *core.Scope, app *state.AppState, testID string, size core.Points) core.Node {
	return motion.IconButton{TestID: testID, Icon: lucide.PhoneOff, Variant: ui.IconButtonFilled, Size: size, IconSize: size * 22 / 52, LabelFunc: func() string { return locales.CallHangUp(cx) },
		Fill: func() core.Color { return core.RGB(callEnd) }, Tint: func() core.Color { return core.RGB(0xFFFFFF) }, OnPress: app.Call.HangUp}
}

// callToggle is a round key that is inverted while what it controls is off.
func callToggle(cx *core.Scope, testID string, size core.Points, off func() bool, on, crossed func() *core.SVG, turnOff, turnOn func(*core.Scope) string, press func()) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.IconButton{
		TestID: testID, Variant: ui.IconButtonFilled, Size: size, IconSize: size * 22 / 52,
		Icon: func() *core.SVG {
			if off() {
				return crossed()
			}
			return on()
		},
		LabelFunc: func() string {
			if off() {
				return turnOn(cx)
			}
			return turnOff(cx)
		},
		Selected: off,
		Fill: func() core.Color {
			if off() {
				return colors.Text()
			}
			return colors.Inset()
		},
		Tint: func() core.Color {
			if off() {
				return colors.Raised()
			}
			return colors.Text()
		},
		OnPress: press,
	}
}

// callRing is a disc behind the avatar that swells to reach times its size with the voice: the agent's in the accent color, the user's in green.
func callRing(cx *core.Scope, call *state.CallState, avatar core.Points, reach float64, strength float32) core.Node {
	colors := ui.ColorsOf(cx)
	size, inset := core.NewAnimatedValue(cx, 1), avatar*(callStage-1)/2
	cx.Effect(func() {
		target := 1.0
		if p := call.Phase(); p == state.CallHearing || p == state.CallSpeaking {
			// Quiet speech shows too.
			target = 1 + (reach-1)*(.35+.65*float64(call.Level.Get()))
		}
		if cx.Env().ReduceMotion() {
			size.Set(target)
			return
		}
		cx.StartAnimation(core.Timing(size, target, core.TimingConfig{Duration: 140 * time.Millisecond, Easing: core.BezierEasing(core.EaseOut)}), nil)
	})
	return core.View{
		Style: core.Style{Position: core.Absolute, Left: core.Pt(inset), Top: core.Pt(inset), Width: core.Pt(avatar), Height: core.Pt(avatar), CornerRadius: avatar / 2, Opacity: core.Alpha(strength), Animated: &core.AnimatedStyle{Scale: size}},
		StyleFunc: func() core.Style {
			if call.Phase() == state.CallHearing {
				return core.Style{Background: theme.StatusSuccess(cx.Dark())}
			}
			return core.Style{Background: colors.Accent()}
		},
	}
}
